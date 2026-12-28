package adapters

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

var (
	commits = regexp.MustCompile(`\bgit\b[^\n|;&]*\bcommit\b`)
	// These swap in other people's versions of files, which is not editing them.
	movesFiles = regexp.MustCompile(`\bgit\b[^\n|;&]*\b(checkout|switch|merge|rebase|pull|reset|restore|stash|cherry-pick|revert|am|clone|worktree)\b`)
	pullURL    = regexp.MustCompile(`https://github\.com/[\w.-]+/[\w.-]+/pull/\d+`)
	onlyURL    = regexp.MustCompile(`^` + pullURL.String() + `$`)
	// shortcut: finds secrets by their name or usual shape, so one with neither still shows.
	secrets   = regexp.MustCompile(`(?i)((?:token|secret|passw(?:or)?d|api[_-]?key|private[_-]?key|authorization:(?: *(?:basic|bearer|token))?|bearer)["']?\s*[=: ]\s*["']?)[^\s"'$]{6,}|()\b(?:sk-|gh[pousr]_|github_pat_|xox[a-z]-|AKIA|eyJ)[\w.-]{8,}|(://[^\s/:@]*:)[^\s/@]+`)
	fileTools = map[string]bool{"Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true, "edit_file": true, "write_file": true}
)

const maxCommand = 400

func callOf(id, tool string, input json.RawMessage) model.Call {
	var in struct {
		Command, Description, URL, Query, Pattern string
		File                                      string `json:"file_path"`
		Notebook                                  string `json:"notebook_path"`
	}
	_ = json.Unmarshal(input, &in)
	c := model.Call{ID: id, Tool: tool, Command: in.Command}
	for _, what := range []string{in.Description, in.File, in.Notebook, in.URL, in.Query, in.Pattern} {
		if what != "" {
			c.What = what
			break
		}
	}
	return c
}

func started(s *model.Session, t time.Time, calls []model.Call) {
	for _, c := range calls {
		c.At = t
		noteRisks(s, t, c)
		s.Pending = append(s.Pending, c)
	}
}

// ended notes what finished tools left behind. changed lists files a shell command changed.
func ended(s *model.Session, t time.Time, answers []answer, changed ...string) {
	for _, a := range answers {
		i := slices.IndexFunc(s.Pending, func(c model.Call) bool { return c.ID == a.id })
		if i < 0 {
			continue
		}
		c := s.Pending[i]
		for j := len(s.Risks) - 1; j >= 0 && s.Risks[j].Call == c.ID; j-- {
			s.Risks[j].Result = map[bool]string{true: "failed", false: "done"}[a.bad]
		}
		s.Pending = slices.Delete(slices.Clone(s.Pending), i, i+1) // copies of the session share the old one
		if commits.MatchString(c.Command) {
			s.GitRuns = append(s.GitRuns, model.GitRun{Text: c.Command, From: c.At, To: t})
		}
		if strings.Contains(c.Command, "gh pr create") {
			for _, line := range strings.Split(plain(a.text), "\n") {
				if line = strings.TrimSpace(line); onlyURL.MatchString(line) && !slices.Contains(s.PRs, line) {
					s.PRs = append(s.PRs, line)
				}
			}
		}
		if !movesFiles.MatchString(c.Command) {
			for _, path := range changed {
				edited(s, path)
			}
		}
		if fileTools[c.Tool] && !a.bad {
			edited(s, c.What)
		}
	}
}

func edited(s *model.Session, path string) {
	if s.Edited == nil {
		s.Edited = map[string]bool{}
	}
	s.Edited[path] = true
}

// shellEdits returns the files Claude Code saw a shell command change.
func shellEdits(r rawLine) []string {
	var paths []string
	_ = json.Unmarshal(r.nested("toolUseResult").nested("bashEditDiff")["changedFiles"], &paths)
	return paths
}

// plain returns a tool's answer as text: it is logged as a string or as blocks.
func plain(raw string) string {
	var s string
	if json.Unmarshal([]byte(raw), &s) == nil {
		return s
	}
	var blocks []struct{ Text string }
	_ = json.Unmarshal([]byte(raw), &blocks)
	for _, b := range blocks {
		s += b.Text + "\n"
	}
	return s
}

// Shown returns c fit for the screen: short, and without anything that looks like a secret.
func Shown(c model.Call) model.Call {
	c.What = clampGoal(secrets.ReplaceAllString(c.What, "$1$2$3•••"))
	c.Command = secrets.ReplaceAllString(strings.TrimSpace(c.Command), "$1$2$3•••")
	if r := []rune(c.Command); len(r) > maxCommand {
		c.Command = string(r[:maxCommand]) + "…"
	}
	return c
}
