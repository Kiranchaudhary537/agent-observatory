package collect

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/adapters"
	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

func shell(ago time.Duration, id, command string) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"cwd":"REPO","message":{"role":"assistant","id":%q,"stop_reason":"tool_use","content":[{"type":"tool_use","id":%q,"name":"Bash","input":{"command":%q,"description":"Do it"}}]}}`+"\n", ts(ago), id, id, command)
}

func answered(ago time.Duration, id, text string, changed ...string) string {
	return fmt.Sprintf(`{"type":"user","timestamp":%q,"cwd":"REPO","toolUseResult":{"bashEditDiff":{"changedFiles":["%s"]}},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":%q,"content":%q}]}}`+"\n",
		ts(ago), strings.Join(changed, `","`), id, text)
}

func TestResultsBelongToTheSessionThatMadeThem(t *testing.T) {
	home, repo := t.TempDir(), filepath.Join(t.TempDir(), "shop")
	const m = time.Minute
	run := func(ago time.Duration, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		at := time.Now().Add(-ago).Format(time.RFC3339)
		cmd.Env = append(os.Environ(), "GIT_COMMITTER_DATE="+at, "GIT_AUTHOR_DATE="+at, "GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	run(0, "init", "-q")
	write(t, filepath.Join(repo, "a.txt"), "one\ntwo\n")
	run(0, "add", ".")
	run(20*m, "commit", "-qm", `Add "a"`)
	run(18*m, "commit", "-q", "--allow-empty", "-m", "Yours, by hand")
	write(t, filepath.Join(repo, "a.txt"), "three\n")
	run(16*m, "commit", "-qam", `Add "a"`) // the same change again, as after an amend

	log := claudeUser(30*m, "go") +
		shell(20*m+time.Second, "c1", `git commit -qm "Add \"a\""`) + answered(20*m-time.Second, "c1", "", repo+"/a.txt", repo+"/b.txt", "/outside/c.txt") +
		shell(19*m, "c2", "git checkout main") + answered(17*m, "c2", "", repo+"/other.txt") +
		shell(16*m+time.Second, "c3", `git commit --amend -m "Add \"a\""`) + answered(16*m-time.Second, "c3", "") +
		shell(15*m, "c4", "gh pr create --fill") + answered(14*m, "c4", "see https://github.com/o/shop/pull/1\nhttps://github.com/o/shop/pull/2\n")
	write(t, filepath.Join(home, ".claude/projects/p/s1.jsonl"), strings.ReplaceAll(log, "REPO", repo))
	write(t, filepath.Join(home, ".claude/projects/p/s2.jsonl"), claudeUser(21*m, "Add \"a\""), claudeReply(1*m, "m", text))
	c := New(home, "goat")
	c.discover()
	all := c.Results()
	if len(all) != 1 {
		t.Fatalf("got results for %d sessions", len(all))
	}
	r := all["claude-code:s1"]
	if len(r.Commits) != 1 || r.Commits[0].Title != `Add "a"` || r.Files != 1 || r.Added != 1 {
		t.Errorf("commits: %+v", r)
	}
	if fmt.Sprint(r.PRs, r.Edited) != "[https://github.com/o/shop/pull/2] [b.txt]" {
		t.Errorf("got %v %v", r.PRs, r.Edited)
	}
}

func TestLiveShowsTheCommandAndItsPrograms(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, ".claude/projects/p/s1.jsonl"), claudeUser(2*time.Second, "go"),
		shell(time.Second, "c1", "sleep 5"), shell(0, "c2", "deploy --token=abcdef123456"), answered(0, "c1", ""))
	c := New(home, "goat")
	c.discover()
	calls := c.Live()["claude-code:s1"].Calls
	if len(calls) != 1 || calls[0].What != "Do it" || calls[0].Command != "deploy --token=•••" {
		t.Errorf("calls: %+v", calls)
	}
	var live model.Live
	parsePS(" 10 1 100 1.5 01:00 /bin/claude\n 11 10 200 50.0 00:09 /a b/node\n 12 11 300 2.0 00:01 git\n 13 1 999 9.0 00:01 other\n").add(&live, 10)
	if live.CPU != 53.5 || live.Memory != 600<<10 || len(live.Procs) != 2 || live.Procs[0].Name != "node" {
		t.Errorf("use: %+v", live)
	}
}

func TestSubagentHasItsOwnDetails(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, ".claude/projects/p/s1.jsonl"), claudeUser(time.Minute, "go"))
	write(t, filepath.Join(home, ".claude/projects/p/s1/subagents/agent-x.jsonl"),
		strings.Replace(claudeUser(0, "look"), "{", `{"isSidechain":true,"sessionId":"s1",`, 1))
	write(t, filepath.Join(home, ".claude/projects/p/s1/subagents/agent-x.meta.json"), `{"description":"Look around","agentType":"Explore"}`)
	c := New(home, "goat")
	c.discover()
	s, ok := c.Session("claude-code", "agent-x")
	if !ok || s.Title != "Look around" || s.Of != "claude-code:s1" || s.Kind != "Explore" {
		t.Errorf("got %v %+v", ok, s)
	}
}

func TestSecretsStayOffTheScreen(t *testing.T) {
	for in, want := range map[string]string{
		`curl -H "Authorization: Bearer abcdef123"`: `curl -H "Authorization: Bearer •••"`,
		`API_KEY=abcdefgh run`:                      `API_KEY=••• run`,
		`git push https://me:hunter22@host/r`:       `git push https://me:•••@host/r`,
		`echo ghp_abcdefgh1234`:                     `echo •••`,
		`go test ./...`:                             `go test ./...`,
	} {
		if got := adapters.Shown(model.Call{Command: in}).Command; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
