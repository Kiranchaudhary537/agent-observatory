package collect

import (
	"path/filepath"
	"testing"
	"time"
)

func TestAlertsOncePerProblem(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude/projects/p")
	write(t, filepath.Join(dir, "before.jsonl"), claudeUser(0, "already waiting"), claudeReply(0, "m", ask))
	p := filepath.Join(dir, "s1.jsonl")
	write(t, p, claudeUser(0, "ship it"))
	c := New(home, "goat")
	c.discover()

	expect := func(step string, want ...Alert) {
		t.Helper()
		c.poll()
		got := c.alerts(time.Now())
		if len(got) != len(want) || len(want) == 1 && got[0] != want[0] {
			t.Errorf("%s: got %+v, want %+v", step, got, want)
		}
	}
	question := Alert{"Claude Code needs your answer", "ship it (shop)"}
	expect("startup is silent")
	write(t, p, claudeReply(0, "m1", ask))
	expect("question", question)
	expect("same question again")
	write(t, p, claudeUser(0, "answer"))
	expect("answered")
	write(t, p, claudeReply(0, "m2", ask))
	expect("second question", question)
	write(t, p, `{"type":"assistant","isApiErrorMessage":true,"error":"rate_limit","timestamp":"`+ts(0)+`","message":{}}`+"\n")
	expect("failure", Alert{"Claude Code failed", "API error: rate limit: ship it (shop)"})

	write(t, filepath.Join(dir, "old.jsonl"), claudeUser(time.Hour, "old"), claudeReply(time.Hour, "m", ask))
	c.discover()
	expect("old question found late")
}
