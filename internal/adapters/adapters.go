package adapters

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

const maxGoalLen = 96

func clampGoal(s string) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > maxGoalLen {
		return string(r[:maxGoalLen-1]) + "…"
	}
	return string(r)
}

func isGoalText(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	// Text the harness injects as if the user had typed it.
	for _, p := range []string{"<", "# AGENTS.md", "Base directory for this skill", "Caveat:", "[Request interrupted"} {
		if strings.HasPrefix(s, p) {
			return false
		}
	}
	return true
}

// replied records a finished turn. Agents often ask in plain text rather than
// with the question tool, so a reply that ends with a question is noted.
func replied(s *model.Session, t time.Time, text string) {
	s.Push(t, "assistant", "Agent replied")
	s.Set(model.StateIdle, model.BasisInferred, "Replied, your turn")
	if strings.HasSuffix(strings.TrimRight(text, " \n\t*_`)\""), "?") {
		s.Asked = true
		s.Activity = "Asked you a question, your turn"
	}
}

func deriveGoal(s *model.Session, text string) {
	if isGoalText(text) {
		s.Prompt = clampGoal(Hide(text))
	}
	if s.Title == "" && isGoalText(text) {
		s.Title = clampGoal(text)
		s.GoalDerived = true
	}
}

func setCWD(s *model.Session, cwd string) {
	if cwd == "" || cwd == s.CWD {
		return
	}
	s.CWD = cwd
	if s.Visited == nil {
		s.Visited = map[string]bool{}
	}
	s.Visited[cwd] = true
	// A session belongs to the first repository it is in. One that starts in a
	// plain folder, such as the home folder, moves to the repository it goes to.
	if root := MainRepo(cwd); s.Root == "" || !s.InRepo && root != "" {
		s.InRepo = root != ""
		if root == "" {
			root = cwd
		}
		s.Root, s.Project = root, filepath.Base(root)
	}
}

// ProjectRoot returns the folder of the project dir belongs to.
func ProjectRoot(dir string) string {
	if root := MainRepo(dir); root != "" {
		return root
	}
	return dir
}

// repoRoot returns the Git repository dir is in, or dir itself. Agents move
// between subfolders, and those are not separate projects.
func repoRoot(dir string) string {
	if root := RepoRoot(dir); root != "" {
		return root
	}
	return dir
}

// RepoRoot returns "" outside a repository.
func RepoRoot(dir string) string {
	for d := dir; d != filepath.Dir(d); d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
	}
	return ""
}

// seen records t as the session's latest activity.
func seen(s *model.Session, t time.Time) {
	if t.IsZero() {
		return
	}
	if s.Started.IsZero() {
		s.Started = t
	}
	if t.After(s.LastEvent) {
		s.LastEvent = t
	}
}

type rawLine map[string]json.RawMessage

func decodeLine(b []byte) rawLine {
	var r rawLine
	if json.Unmarshal(b, &r) != nil {
		return nil
	}
	return r
}

func (r rawLine) str(key string) string {
	var s string
	_ = json.Unmarshal(r[key], &s)
	return s
}

func (r rawLine) int(key string) int64 {
	var n int64
	_ = json.Unmarshal(r[key], &n)
	return n
}

func (r rawLine) float(key string) float64 {
	var n float64
	_ = json.Unmarshal(r[key], &n)
	return n
}

func (r rawLine) bool(key string) bool {
	var v bool
	_ = json.Unmarshal(r[key], &v)
	return v
}

func (r rawLine) time(key string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, r.str(key))
	return t
}

func (r rawLine) nested(key string) rawLine {
	var n rawLine
	_ = json.Unmarshal(r[key], &n)
	return n
}

type content struct {
	tool       string
	text       string // first block that reads like something a person typed
	last       string // last block
	hasText    bool
	toolResult bool
	errors     []string // from failed tools
	calls      []model.Call
	answers    []answer
}

type answer struct {
	id   string
	text string
	bad  bool
}

// contentOf summarizes a message body, which is either a string or a block list.
func contentOf(r rawLine) content {
	var c content
	var s string
	if json.Unmarshal(r["content"], &s) == nil {
		c.text, c.last, c.hasText = s, s, s != ""
		return c
	}
	var blocks []struct {
		Type  string          `json:"type"`
		Name  string          `json:"name"`
		Text  string          `json:"text"`
		Bad   bool            `json:"is_error"`
		Body  json.RawMessage `json:"content"`
		ID    string          `json:"id"`
		Of    string          `json:"tool_use_id"`
		Input json.RawMessage `json:"input"`
	}
	_ = json.Unmarshal(r["content"], &blocks)
	for _, b := range blocks {
		switch b.Type {
		case "tool_use":
			c.tool = b.Name
			c.calls = append(c.calls, callOf(b.ID, b.Name, b.Input))
		case "tool_result":
			c.toolResult = true
			c.answers = append(c.answers, answer{b.Of, string(b.Body), b.Bad})
			if b.Bad {
				c.errors = append(c.errors, string(b.Body))
			}
		case "text", "input_text":
			c.hasText, c.last = true, b.Text
			if !isGoalText(c.text) {
				c.text = b.Text
			}
		}
	}
	return c
}

// Tools that block until the person answers.
var asksUser = map[string]bool{
	"AskUserQuestion": true, "ExitPlanMode": true,
	"ask_user_question": true, "exit_plan_mode": true,
	"request_user_input": true,
}

// toolErrors notes each error's text without its numbers, because line numbers
// and timings change between tries at the same thing.
func toolErrors(s *model.Session, t time.Time, errors []string) {
	for _, text := range errors {
		if strings.Contains(text, "The user doesn't want to") { // you declined
			continue
		}
		text = strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return -1
			}
			return r
		}, text[:min(len(text), 300)])
		if s.Errors.Times == nil {
			s.Errors.Times = map[string]int{}
		}
		s.Errors.Times[text]++
		s.Errors.Count, s.Errors.At = s.Errors.Times[text], t
	}
}

func useTool(s *model.Session, t time.Time, name string) {
	s.Steps++
	s.Push(t, "tool", "Tool: "+name)
	if asksUser[name] {
		s.Set(model.StateWaiting, model.BasisInferred, "Waiting for your answer")
		return
	}
	s.Set(model.StateWorking, model.BasisInferred, "Using "+name)
}

func jsonlFiles(root string, skip func(path string, d fs.DirEntry) bool) []string {
	var out []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if skip != nil && skip(p, d) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() && strings.HasSuffix(p, ".jsonl") {
			out = append(out, p)
		}
		return nil
	})
	return out
}
