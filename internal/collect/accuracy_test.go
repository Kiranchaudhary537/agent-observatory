package collect

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

func forked(line string) string {
	return strings.Replace(line, `{"type"`, `{"forkedFrom":{"sessionId":"s1"},"type"`, 1)
}

func TestForkCountsOnlyItsOwnWork(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude/projects/p")
	user, reply := claudeUser(0, "goal"), claudeReply(0, "m1", text)
	write(t, filepath.Join(dir, "s1.jsonl"), user, reply)
	write(t, filepath.Join(dir, "unused.jsonl"), forked(user), forked(reply))
	write(t, filepath.Join(dir, "used.jsonl"), forked(user), forked(reply), claudeUser(0, "more"), claudeReply(0, "m2", text))
	c := New(home, "goat")
	c.discover()
	snap := c.Snapshot()
	if len(snap.Sessions) != 2 {
		t.Fatalf("got %d sessions, want the original and the used fork", len(snap.Sessions))
	}
	for _, s := range snap.Sessions {
		if s.Title != "goal" || s.OutputTokens != 5 || s.Turns != 1 {
			t.Errorf("%s: %+v", s.ID, s)
		}
	}
	if u, sessions := total(c.Usage(), ""); sessions != 2 || u.Output != 10 || u.Turns != 2 {
		t.Errorf("usage: %+v in %d sessions", u, sessions)
	}
}

func TestCommandCodeChatRunByClaudeIsOneSession(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, ".commandcode/projects/p/s1.jsonl"),
		ccLine(0, "user", "", `{"type":"text","text":"go"}`))
	write(t, filepath.Join(home, ".claude/projects/p/s1.jsonl"), claudeUser(0, "wrapped"), claudeReply(0, "m1", bash))
	c := New(home, "goat")
	c.discover()
	if s := only(t, c); s.Harness != "command-code" || s.State != "running" {
		t.Errorf("%+v", s)
	}
	if u, sessions := total(c.Usage(), ""); sessions != 1 || u.Output != 5 || u.Turns != 1 {
		t.Errorf("usage: %+v in %d sessions", u, sessions)
	}
}

func TestClaudeProcessCorrectsTheLog(t *testing.T) {
	vscode := func(s string) string { return strings.Replace(s, `{"type"`, `{"entrypoint":"claude-vscode","type"`, 1) }
	headless := func(s string) string { return strings.Replace(s, `{"type"`, `{"entrypoint":"sdk-cli","type"`, 1) }
	record := func(pid int, status string) string {
		return fmt.Sprintf(`{"pid":%d,"sessionId":"s1","status":%q,"waitingFor":"permission prompt"}`, pid, status)
	}
	old := time.Hour
	for name, c := range map[string]struct {
		ago    time.Duration
		mark   func(string) string
		block  string
		record string
		want   string
	}{
		"closed mid-task":       {0, vscode, bash, "", "idle"},
		"closed at a question":  {old, vscode, ask, "", "idle"},
		"crashed":               {0, vscode, bash, record(1<<30, "busy"), "idle"},
		"long quiet command":    {old, vscode, bash, record(os.Getpid(), "busy"), "working"},
		"permission prompt":     {0, vscode, bash, record(os.Getpid(), "waiting"), "waiting"},
		"headless, no record":   {0, headless, bash, "", "running"},
		"replied, still open":   {0, vscode, text, record(os.Getpid(), "idle"), "idle"},
		"finished, then closed": {old, vscode, text, "", "finished"},
		"open since yesterday":  {24 * time.Hour, vscode, text, record(os.Getpid(), "idle"), "idle"},
		"busy, not yet logged":  {old, vscode, text, record(os.Getpid(), "busy"), "working"},
	} {
		home := t.TempDir()
		p := filepath.Join(home, ".claude/projects/p/s1.jsonl")
		write(t, p, c.mark(claudeUser(c.ago, "fix")), claudeReply(c.ago, "m", c.block))
		mod := time.Now().Add(-c.ago)
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(home, ".claude/sessions"), 0o755); err != nil {
			t.Fatal(err)
		}
		if c.record != "" {
			write(t, filepath.Join(home, ".claude/sessions/1.json"), c.record)
		}
		col := New(home, "goat")
		col.discover()
		col.poll()
		if s := only(t, col); s.State != c.want {
			t.Errorf("%s: got %s (%s), want %s", name, s.State, s.Activity, c.want)
		}
	}
}

func TestOpenChatsAreAlwaysListed(t *testing.T) {
	home := t.TempDir()
	c := New(home, "goat")
	c.discover()
	log := func(id string) string { return filepath.Join(home, ".claude/projects/p", id+".jsonl") }
	open := func(id, status string) {
		write(t, filepath.Join(home, ".claude/sessions", id+".json"),
			fmt.Sprintf(`{"pid":%d,"sessionId":%q,"cwd":"/w/shop","status":%q,"statusUpdatedAt":%d}`, os.Getpid(), id, status, time.Now().UnixMilli()))
	}
	// Each appears on the next poll, without waiting for the slower search.
	open("new", "busy")
	write(t, log("new"), claudeUser(0, "fix"))
	open("unused", "idle")
	write(t, log("unused"), `{"type":"mode","mode":"normal"}`)
	month := 30 * 24 * time.Hour
	for _, id := range []string{"old", "closed"} {
		write(t, log(id), claudeUser(month, "fix"), claudeReply(month, "m", text))
		if err := os.Chtimes(log(id), time.Now().Add(-month), time.Now().Add(-month)); err != nil {
			t.Fatal(err)
		}
	}
	open("old", "busy")
	c.poll()
	c.poll() // an old one stays
	got := map[string]model.Session{}
	for _, s := range c.Snapshot().Sessions {
		got[s.ID] = s
		if !s.OpenNow || s.Project != "shop" || s.LastEvent.IsZero() || s.Stuck != nil {
			t.Errorf("%s: %+v", s.ID, s)
		}
	}
	if len(got) != 3 || got["new"].State != "running" || got["unused"].State != "idle" || got["old"].State != "working" {
		t.Errorf("got %+v", got)
	}
}

func TestProjectIsTheRepositoryNotTheSubfolder(t *testing.T) {
	home := t.TempDir()
	repo := filepath.Join(home, "shop")
	for _, dir := range []string{filepath.Join(repo, ".git"), filepath.Join(repo, "api", "src")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	p := filepath.Join(home, ".claude/projects/p/s1.jsonl")
	write(t, p, strings.Replace(claudeUser(0, "fix"), "/w/shop", filepath.Join(repo, "api", "src"), 1), claudeReply(0, "m", text))
	c := New(home, "goat")
	c.discover()
	if s := only(t, c); s.Project != "shop" {
		t.Errorf("got project %q, want shop", s.Project)
	}
}
