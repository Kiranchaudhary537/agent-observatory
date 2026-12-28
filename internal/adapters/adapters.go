package adapters

import (
	"encoding/json"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"agent-observatory/internal/model"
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

func deriveGoal(s *model.Session, text string) {
	if s.Title == "" && isGoalText(text) {
		s.Title = clampGoal(text)
		s.GoalDerived = true
	}
}

func setCWD(s *model.Session, cwd string) {
	if cwd != "" {
		s.CWD = cwd
		s.Project = filepath.Base(cwd)
	}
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
	hasText    bool
	toolResult bool
}

// contentOf summarizes a message body, which is either a string or a block list.
func contentOf(r rawLine) content {
	var c content
	var s string
	if json.Unmarshal(r["content"], &s) == nil {
		c.text, c.hasText = s, s != ""
		return c
	}
	var blocks []struct {
		Type string `json:"type"`
		Name string `json:"name"`
		Text string `json:"text"`
	}
	_ = json.Unmarshal(r["content"], &blocks)
	for _, b := range blocks {
		switch b.Type {
		case "tool_use":
			c.tool = b.Name
		case "tool_result":
			c.toolResult = true
		case "text", "input_text":
			c.hasText = true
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

func useTool(s *model.Session, t time.Time, name string) {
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
