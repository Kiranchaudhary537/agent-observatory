package collect

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

func ts(ago time.Duration) string { return time.Now().Add(-ago).UTC().Format(time.RFC3339Nano) }

func write(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(strings.Join(lines, "")); err != nil {
		t.Fatal(err)
	}
}

func claudeUser(ago time.Duration, text string) string {
	return fmt.Sprintf(`{"type":"user","timestamp":%q,"cwd":"/w/shop","message":{"role":"user","content":%q}}`+"\n", ts(ago), text)
}

func claudeReply(ago time.Duration, id, block string) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":%q,"model":"claude-x","stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":100},"content":[%s]}}`+"\n", ts(ago), id, block)
}

func ccLine(ago time.Duration, role, extra, block string) string {
	return fmt.Sprintf(`{"type":"message","timestamp":%q,%s"message":{"role":%q,"content":[%s]}}`+"\n", ts(ago), extra, role, block)
}

const (
	text = `{"type":"text","text":"SECRET-REPLY"}`
	bash = `{"type":"tool_use","name":"Bash","input":{"command":"SECRET-ARGS"}}`
	ask  = `{"type":"tool_use","name":"AskUserQuestion","input":{}}`
)

func only(t *testing.T, c *Collector) model.Session {
	t.Helper()
	snap := c.Snapshot()
	if len(snap.Sessions) != 1 {
		t.Fatalf("got %d sessions, want 1", len(snap.Sessions))
	}
	return snap.Sessions[0]
}

func TestClaudeStates(t *testing.T) {
	old := 2 * time.Hour
	cases := []struct {
		name, state, basis string
		wrote              time.Duration
		lines              []string
	}{
		{"writing now", "running", "observed", 0, []string{claudeUser(time.Second, "fix"), claudeReply(0, "m", bash)}},
		{"quiet tool", "working", "inferred", time.Minute, []string{claudeUser(time.Minute, "fix"), claudeReply(time.Minute, "m", bash)}},
		{"stalled tool", "idle", "inferred", old, []string{claudeUser(old, "fix"), claudeReply(old, "m", bash)}},
		{"asked a question", "waiting", "inferred", old, []string{claudeUser(old, "fix"), claudeReply(old, "m", ask)}},
		{"just replied", "idle", "inferred", 0, []string{claudeUser(time.Second, "fix"), claudeReply(0, "m", text)}},
		{"replied long ago", "finished", "inferred", old, []string{claudeUser(old, "fix"), claudeReply(old, "m", text)}},
		{"api error", "failed", "explicit", 0, []string{claudeUser(time.Second, "fix"),
			`{"type":"assistant","isApiErrorMessage":true,"error":"rate_limit","timestamp":"` + ts(0) + `","message":{}}` + "\n"}},
		{"recovered from error", "running", "observed", 0, []string{claudeUser(time.Second, "fix"),
			`{"type":"assistant","isApiErrorMessage":true,"error":"rate_limit","timestamp":"` + ts(time.Second) + `","message":{}}` + "\n", claudeUser(0, "again")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			p := filepath.Join(home, ".claude/projects/p/s1.jsonl")
			write(t, p, tc.lines...)
			mod := time.Now().Add(-tc.wrote)
			if err := os.Chtimes(p, mod, mod); err != nil {
				t.Fatal(err)
			}
			c := New(home, "goat")
			c.discover()
			if s := only(t, c); s.State != tc.state || s.StateBasis != tc.basis {
				t.Errorf("got %s/%s (%s), want %s/%s", s.State, s.StateBasis, s.Activity, tc.state, tc.basis)
			}
		})
	}
}

func TestIncrementalReadPartialLineAndTruncation(t *testing.T) {
	home := t.TempDir()
	p := filepath.Join(home, ".claude/projects/p/s1.jsonl")
	reply := claudeReply(0, "m1", text)
	write(t, p, claudeUser(0, "first goal"), "not json\n", reply, reply, reply[:40])
	c := New(home, "goat")
	c.discover()
	s := only(t, c)
	if s.Title != "first goal" || !s.GoalDerived || s.Project != "shop" {
		t.Errorf("bad goal: %+v", s)
	}
	if s.InputTokens != 110 || s.OutputTokens != 5 {
		t.Errorf("one message logged on two lines was not counted once: in %d out %d", s.InputTokens, s.OutputTokens)
	}

	write(t, p, reply[40:], claudeReply(0, "m2", bash))
	c.poll()
	if s := only(t, c); s.InputTokens != 220 || s.State != model.StateRunning {
		t.Errorf("append after partial line: in %d state %s", s.InputTokens, s.State)
	}

	if err := os.WriteFile(p, []byte(claudeUser(0, "new goal")), 0o644); err != nil {
		t.Fatal(err)
	}
	c.poll()
	if s := only(t, c); s.Title != "new goal" || s.InputTokens != 0 {
		t.Errorf("truncated file was not re-read: %+v", s)
	}
}

func TestOldLogsStayUnloaded(t *testing.T) {
	home := t.TempDir()
	p := filepath.Join(home, ".claude/projects/p/s1.jsonl")
	write(t, p, claudeUser(0, "ancient"))
	mod := time.Now().Add(-maxAge - time.Hour)
	if err := os.Chtimes(p, mod, mod); err != nil {
		t.Fatal(err)
	}
	c := New(home, "goat")
	c.discover()
	c.discover()
	if n := len(c.files); n != 0 {
		t.Errorf("loaded %d logs past the age limit", n)
	}
}

func TestTranscriptTextNeverLeaves(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, ".claude/projects/p/s1.jsonl"),
		claudeUser(0, "the goal"), claudeUser(0, "SECRET-PROMPT"), claudeReply(0, "m", text+","+bash),
		`{"type":"user","timestamp":"`+ts(0)+`","message":{"role":"user","content":[{"type":"tool_result","content":"SECRET-OUTPUT"}]}}`+"\n")
	write(t, filepath.Join(home, ".claude.json"),
		`{"oauthAccount":{"emailAddress":"SECRET-EMAIL"},"cachedUsageUtilization":{"fetchedAtMs":1,"accountUuid":"SECRET-ID","utilization":{"five_hour":{"utilization":1,"resets_at":"2099-01-01T00:00:00Z"}}}}`)
	c := New(home, "goat")
	c.discover()
	detail, ok := c.Session("claude-code", "s1")
	if !ok || len(detail.Events) == 0 {
		t.Fatal("no session detail")
	}
	b, err := json.Marshal([]any{c.Snapshot(), detail})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "SECRET") {
		t.Errorf("private text reached the API: %s", b)
	}
}

func TestCommandCodeCredits(t *testing.T) {
	home := t.TempDir()
	p := filepath.Join(home, ".commandcode/projects/p/s1.jsonl")
	write(t, p, ccLine(time.Minute, "user", "", `{"type":"text","text":"build it"}`),
		ccLine(time.Minute, "user", "", `{"type":"text","text":"Insufficient credits"}`))
	c := New(home, "goat")
	c.discover()
	sub := func() model.Subscription { return c.Snapshot().Subscriptions[0] }
	if s := only(t, c); s.State != "failed" || s.Turns != 1 || s.Title != "build it" {
		t.Errorf("credit error: %+v", s)
	}
	if sub().State != "blocked" {
		t.Errorf("subscription not blocked: %+v", sub())
	}
	write(t, p, ccLine(time.Second, "assistant", `"model":"agent:claude-code",`, text))
	c.poll()
	if sub().State != "blocked" {
		t.Error("a reply billed to another harness cleared the credit error")
	}
	write(t, p, ccLine(0, "assistant", `"model":"open/model",`, text))
	c.poll()
	if sub().State != "ok" {
		t.Errorf("a paid reply did not clear the credit error: %+v", sub())
	}
}

func TestCodexQuotaAndSubagents(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".codex/sessions/2026/01/01")
	meta := func(id, source string) string {
		return fmt.Sprintf(`{"type":"session_meta","timestamp":%q,"payload":{"id":%q,"cwd":"/w/api","source":%s}}`+"\n", ts(0), id, source)
	}
	ev := func(body string) string {
		return fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{%s}}`+"\n", ts(0), body)
	}
	null := ev(`"type":"token_count","rate_limits":{"primary":null,"secondary":null}`)
	write(t, filepath.Join(dir, "rollout-a.jsonl"), meta("parent", `"vscode"`), ev(`"type":"task_started"`), ev(`"type":"task_complete"`), null)
	write(t, filepath.Join(dir, "rollout-b.jsonl"), meta("child", `{"subagent":{"thread_spawn":{"parent_thread_id":"parent"}}}`), ev(`"type":"task_started"`))
	c := New(home, "goat")
	c.discover()
	if s := only(t, c); s.ID != "parent" || s.State != "finished" || s.Subagents != 1 {
		t.Errorf("parent session: %+v", s)
	}
	codex := func() model.Subscription { return c.Snapshot().Subscriptions[2] }
	if len(codex().Windows) != 0 {
		t.Errorf("empty rate limits were shown as a reading: %+v", codex())
	}

	limit := func(used int, reset time.Time) string {
		return ev(fmt.Sprintf(`"type":"token_count","rate_limits":{"plan_type":"free","primary":{"used_percent":%d,"window_minutes":43200,"resets_at":%d}}`, used, reset.Unix()))
	}
	write(t, filepath.Join(dir, "rollout-a.jsonl"), limit(100, time.Now().Add(time.Hour)), null)
	c.discover()
	if s := codex(); s.State != "blocked" || s.Plan != "free" || s.Windows[0].Name != "30 days" {
		t.Errorf("limit reached: %+v", s)
	}
	write(t, filepath.Join(dir, "rollout-a.jsonl"), limit(100, time.Now().Add(-time.Hour)))
	c.discover()
	if s := codex(); s.State != "ok" || s.Windows[0].UsedPercent != nil {
		t.Errorf("a window that has reset still shows old usage: %+v", s)
	}
}
