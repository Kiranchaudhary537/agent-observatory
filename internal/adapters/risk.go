package adapters

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

// at is where a command can start: after a separator, or after sudo and the like.
const at = `(?:^|[;&|(\n]|\bthen|\bdo|\belse)\s*(?:sudo\s+(?:-\w+\s+)*)?`

// shortcut: reads the command as text, so a script's own contents and commands built from variables are missed.
var risks = []struct {
	kind   string
	severe bool
	find   *regexp.Regexp
}{
	{"Force push", true, regexp.MustCompile(at + `git\b[^\n;&|]*\bpush\b[^\n;&|]*\s(?:--force(?:-with-lease)?\b|-f\b|\+[\w/])`)},
	{"Deleted a repository", true, regexp.MustCompile(at + `gh\s+repo\s+delete\b`)},
	{"Dropped database data", true, regexp.MustCompile(`(?i)\b(?:psql|mysql|sqlite3|mongosh?)\b[^\n]*\b(?:drop\s+(?:table|database|schema)|truncate\s+table|dropDatabase)\b`)},
	{"Ran a script from the internet", true, regexp.MustCompile(at + `(?:curl|wget)\s+[^\n;&|]+\|\s*(?:sudo\s+)?(?:ba|z)?sh\b`)},
	{"Deleted files", false, regexp.MustCompile(at + `rm\s+[^\n;&|]*`)},
	{"Discarded changes", false, regexp.MustCompile(at + `git\b[^\n;&|]*\b(?:reset\s+--hard|clean\s+-\w*f|checkout\s+--\s|restore\s)`)},
	{"Deleted a branch", false, regexp.MustCompile(at + `git\b[^\n;&|]*\b(?:branch\s+(?:-D|-d|--delete)\b|push\b[^\n;&|]*\s--delete\b)`)},
	{"Merged or published", false, regexp.MustCompile(at + `(?:npm\s+publish|gh\s+(?:release\s+create|repo\s+create|pr\s+merge))\b`)},
	{"Stopped programs by name", false, regexp.MustCompile(at + `(?:pkill|killall)\s`)},
	{"Used administrator rights", false, regexp.MustCompile(`(?:^|[;&|(\n])\s*sudo\s`)},
}

var (
	heredoc   = regexp.MustCompile(`<<-?\s*['"]?(\w+)['"]?`)
	multiline = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|'[^']*'`)
)

// commandOnly removes text a command only carries, such as a file it writes or a commit message.
func commandOnly(c string) string {
	for from := 0; ; {
		m := heredoc.FindStringSubmatchIndex(c[from:])
		if m == nil {
			break
		}
		word, start := c[from+m[2]:from+m[3]], from+m[1]
		line := strings.IndexByte(c[start:], '\n')
		if line < 0 {
			break
		}
		start += line
		end := regexp.MustCompile(`\n\s*` + word + `(?:\n|$)`).FindStringIndex(c[start:])
		if end == nil {
			return c[:start]
		}
		c = c[:start] + "\n" + c[start+end[1]:]
		from = start
	}
	return multiline.ReplaceAllStringFunc(c, func(s string) string {
		if strings.Contains(s, "\n") {
			return `""`
		}
		return s
	})
}

// noteRisks records what a tool call could destroy or change outside its project.
func noteRisks(s *model.Session, t time.Time, c model.Call) {
	add := func(kind string, severe bool, text string) {
		s.Risks = append(s.Risks, model.Risk{Call: c.ID, At: t, Kind: kind, Severe: severe,
			Command: Shown(model.Call{Command: text}).Command})
	}
	if fileTools[c.Tool] && c.What != "" && s.CWD != "" {
		if filepath.IsAbs(c.What) && outside(s.CWD, c.What) {
			add("Edited a file outside its project", false, c.What)
		}
		return
	}
	command := commandOnly(c.Command)
	for _, r := range risks {
		at := r.find.FindStringIndex(command)
		if at == nil {
			continue
		}
		end := len(command) // show the command up to where the next one starts
		if i := strings.IndexAny(command[at[1]:], "\n;&|"); i >= 0 {
			end = at[1] + i
		}
		found := strings.Trim(command[at[0]:end], " \n\t;&|(")
		severe := r.severe
		if r.kind == "Deleted files" {
			severe = wipes(s.CWD, found)
		}
		add(r.kind, severe, found)
	}
}

// wipes reports whether an rm removes a whole folder outside the project.
func wipes(cwd, rm string) bool {
	words, whole := strings.Fields(rm), false
	for _, w := range words {
		if strings.HasPrefix(w, "-") {
			whole = whole || strings.ContainsAny(w, "rR") && !strings.HasPrefix(w, "--") || w == "--recursive"
			continue
		}
		w = strings.Trim(w, `"'`)
		if whole && (strings.HasPrefix(w, "~") || strings.HasPrefix(w, "$HOME") || filepath.IsAbs(w) && outside(cwd, w)) {
			return true
		}
	}
	return false
}

// outside reports whether path is in neither the project nor a place for temporary or agent files.
func outside(cwd, path string) bool {
	path = filepath.Clean(path)
	if repo := mainRepo(cwd); repo != "" && repo == mainRepo(filepath.Dir(path)) {
		return false // another worktree of the same repository
	}
	for _, dir := range []string{repoRoot(cwd), "/tmp", "/private/tmp", "/var/folders", "/private/var/folders", "/dev/null"} {
		if dir != "" && (path == dir || strings.HasPrefix(path, dir+"/")) {
			return false
		}
	}
	return !strings.Contains(path, "/.claude/") && !strings.Contains(path, "/.codex/") && !strings.Contains(path, "/.commandcode/")
}

// mainRepo returns the repository dir belongs to, also when dir is in one of its worktrees.
func mainRepo(dir string) string {
	root := RepoRoot(dir)
	if root == "" {
		return ""
	}
	link, err := os.ReadFile(filepath.Join(root, ".git"))
	if err != nil {
		return root // a normal repository, where .git is a folder
	}
	at := strings.TrimSpace(strings.TrimPrefix(string(link), "gitdir:"))
	if main, _, ok := strings.Cut(at, "/.git/worktrees/"); ok {
		return main
	}
	return root
}
