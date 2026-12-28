package collect

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

func TestNetworkConnectsSessions(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude/projects/p")
	with := func(line, extra string) string { return strings.Replace(line, "{", "{"+extra+",", 1) }
	fork := func(from string) string { return `"forkedFrom":{"sessionId":"` + from + `"}` }
	write(t, filepath.Join(dir, "a.jsonl"), claudeUser(0, "original"), claudeReply(0, "m1", text))
	// b is a fork of a that was never used; c is a fork of b.
	write(t, filepath.Join(dir, "b.jsonl"), with(claudeUser(0, "original"), fork("a")))
	write(t, filepath.Join(dir, "c.jsonl"), with(claudeUser(0, "original"), fork("b")), claudeUser(0, "go on"), claudeReply(0, "m2", text))
	write(t, filepath.Join(dir, "d.jsonl"),
		with(claudeUser(0, "from a"), `"origin":{"kind":"peer","from":"local_1","name":"x"}`),
		with(claudeUser(0, "from a by name"), `"origin":{"kind":"peer","from":"uds:/s","name":"orig…"}`),
		with(claudeUser(0, "hand-back"), `"origin":{"kind":"peer","from":"a1","senderTaskId":"a1"}`),
		with(claudeUser(0, "done"), `"origin":{"kind":"task-notification"}`), claudeReply(0, "m3", text))
	write(t, filepath.Join(dir, "a/subagents/agent-x.jsonl"),
		with(claudeUser(0, "do it"), `"isSidechain":true,"sessionId":"a"`), with(claudeReply(0, "m4", text), `"isSidechain":true,"sessionId":"a"`))
	write(t, filepath.Join(dir, "a/subagents/agent-x.meta.json"), `{"description":"Check the logs","agentType":"Explore","finished":true}`)
	app := filepath.Join(home, "Library/Application Support/Claude/claude-code-sessions/u/v")
	write(t, filepath.Join(app, "local_1.json"), `{"sessionId":"local_1","cliSessionId":"a"}`)
	write(t, filepath.Join(app, "local_2.json"), `{"sessionId":"local_2","cliSessionId":"d","spawnedFrom":{"sessionId":"local_1"}}`)

	c := New(home, "goat")
	c.discover()
	n := c.Network()
	got := map[string]int{}
	for _, l := range n.Links {
		got[strings.ReplaceAll(l.From+">"+l.To+" "+l.Kind, "claude-code:", "")] = l.Count
	}
	want := map[string]int{"a>c fork": 1, "a>d message": 1, "a>d started": 1}
	if len(got) != len(want) {
		t.Errorf("links: %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: got %d, want %d (%v)", k, got[k], v, got)
		}
	}
	if len(n.Subagents) != 1 || n.Subagents[0].Task != "Check the logs" || n.Subagents[0].State != model.StateFinished || n.Subagents[0].Session != "claude-code:a" {
		t.Errorf("subagents: %+v", n.Subagents)
	}

	a, _ := c.Session("claude-code", "a")
	if a.Open.URL != "claude://code/continue?session=local_1" || a.Open.Command != "cd '/w/shop' && claude --resume 'a'" {
		t.Errorf("open: %+v", a.Open)
	}
	if d, _ := c.Session("claude-code", "d"); d.Turns != 0 {
		t.Errorf("messages from agents counted as yours: %d", d.Turns)
	}
	c.running = map[string]process{"c": {}}
	if s, _ := c.Session("claude-code", "c"); s.Open.Command != "" || s.Open.Note == "" {
		t.Errorf("an open chat must not be resumed twice: %+v", s.Open)
	}
	if q := quote("it's"); q != `'it'\''s'` {
		t.Errorf("quote: %s", q)
	}
}

func TestForecast(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		used, elapsed, end, out float64 // hours into a 100-hour window
	}{
		{used: 40, elapsed: 50, end: 80},
		{used: 50, elapsed: 25, out: 50},
		{used: 3, elapsed: 50},
		{used: 50, elapsed: 2},
	} {
		h := func(n float64) time.Duration { return time.Duration(n * float64(time.Hour)) }
		reset := now.Add(h(100 - c.elapsed))
		w := model.QuotaWindow{UsedPercent: &c.used, ResetsAt: &reset, Length: h(100)}
		forecast(&w, now)
		if (w.EndPercent != nil) != (c.end > 0) || c.end > 0 && (*w.EndPercent-c.end > 0.01 || c.end-*w.EndPercent > 0.01) {
			t.Errorf("%+v: end %v", c, w.EndPercent)
		}
		if (w.RunsOutAt != nil) != (c.out > 0) || c.out > 0 && w.RunsOutAt.Sub(w.StartsAt.Add(h(c.out))).Abs() > time.Second {
			t.Errorf("%+v: runs out %v", c, w.RunsOutAt)
		}
	}
}

func TestAlertsForPlainQuestionsAndLimits(t *testing.T) {
	home := t.TempDir()
	p := filepath.Join(home, ".claude/projects/p/s1.jsonl")
	write(t, p, claudeUser(0, "ship it"))
	c := New(home, "goat")
	c.discover()
	c.alerts(time.Now())

	write(t, p, claudeReply(0, "m1", `{"type":"text","text":"Ready. **Should I ship it?**"}`))
	c.poll()
	want := Alert{"Claude Code asked you a question", "ship it (shop)"}
	if got := c.alerts(time.Now()); len(got) != 1 || got[0] != want {
		t.Errorf("question: %+v", got)
	}
	if got := c.alerts(time.Now()); len(got) != 0 {
		t.Errorf("same question: %+v", got)
	}
	used, reset := 85.0, time.Now().Add(time.Hour)
	c.quotas.claude = reading{at: time.Now(), windows: []model.QuotaWindow{{Name: "5 hours", UsedPercent: &used, ResetsAt: &reset, Length: 5 * time.Hour}}}
	if got := c.alerts(time.Now()); len(got) != 1 || got[0].Title != "Claude Code has used 85% of its limit" {
		t.Errorf("limit: %+v", got)
	}
	if got := c.alerts(time.Now()); len(got) != 0 {
		t.Errorf("same limit: %+v", got)
	}
}
