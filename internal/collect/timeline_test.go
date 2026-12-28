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

func toolResult(ago time.Duration, failed bool, text string) string {
	return fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":[{"type":"tool_result","is_error":%v,"content":%q}]}}`+"\n", ts(ago), failed, text)
}

func TestTimelineSplitsWorkWaitingAndQuiet(t *testing.T) {
	home := t.TempDir()
	const m = time.Minute
	write(t, filepath.Join(home, ".claude/projects/p/s1.jsonl"),
		claudeUser(200*m, "go"), claudeReply(195*m, "m1", bash), toolResult(190*m, false, "ok"), // 10 working
		claudeReply(189*m, "m2", ask), toolResult(169*m, false, "answer"), // 1 working, 20 waiting
		claudeReply(168*m, "m3", bash), toolResult(128*m, false, "slow"), // 1 working, 40 quiet
		claudeReply(127*m, "m4", bash),                           // 1 working, then closed
		claudeUser(60*m, "again"), claudeReply(58*m, "m5", text)) // 2 working
	c := New(home, "goat")
	c.discover()
	tracks := c.Timeline()
	if len(tracks) != 1 {
		t.Fatalf("got %d tracks", len(tracks))
	}
	got := ""
	for _, s := range tracks[0].Spans {
		got += fmt.Sprintf("%s %d, ", s.Kind, (s.To-s.From+30)/60)
	}
	if want := "working 11, waiting 20, working 1, quiet 40, working 1, working 2, "; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestStuckAgents(t *testing.T) {
	home := t.TempDir()
	p := filepath.Join(home, ".claude/projects/p/s1.jsonl")
	write(t, p, claudeUser(0, "fix it"))
	c := New(home, "goat")
	c.discover()
	c.alerts(time.Now())
	fail := func(line int) {
		write(t, p, claudeReply(0, fmt.Sprint(line), bash), toolResult(0, true, fmt.Sprintf("line %d: broken", line)))
	}

	fail(1)
	write(t, p, toolResult(0, false, "edited"))
	fail(22)
	for range 3 {
		write(t, p, toolResult(0, true, "The user doesn't want to proceed"))
	}
	c.poll()
	if s := only(t, c); s.Stuck != nil {
		t.Errorf("two errors: %+v", s.Stuck)
	}
	fail(333)
	c.poll()
	if s := only(t, c); s.Stuck == nil || s.Stuck.Kind != "repeat" || s.Stuck.Count != 3 {
		t.Errorf("three errors: %+v", s.Stuck)
	}
	if got := c.alerts(time.Now()); len(got) != 1 || !strings.Contains(got[0].Title, "may be stuck") {
		t.Errorf("alert: %+v", got)
	}
	write(t, p, claudeUser(0, "try another way"))
	c.poll()
	if s := only(t, c); s.Stuck != nil {
		t.Errorf("after your message: %+v", s.Stuck)
	}

	q := filepath.Join(home, ".claude/projects/p/s2.jsonl")
	write(t, q, claudeUser(17*time.Minute, "build"), claudeReply(16*time.Minute, "m", bash))
	old := time.Now().Add(-16 * time.Minute)
	if err := os.Chtimes(q, old, old); err != nil {
		t.Fatal(err)
	}
	c.discover()
	c.running = map[string]process{"s1": {Status: "busy"}, "s2": {Status: "busy"}}
	got := c.alerts(time.Now())
	if len(got) != 1 || !strings.HasPrefix(got[0].Body, "No output for 15 minutes") {
		t.Errorf("quiet: %+v", got)
	}
}

func TestTwoLogsOfOneChatCountOnce(t *testing.T) {
	got := merge([]model.Span{{Kind: "working", From: 0, To: 10}, {Kind: "quiet", From: 10, To: 40}},
		[]model.Span{{Kind: "working", From: 5, To: 20}, {Kind: "waiting", From: 30, To: 50}})
	want := "[{working 0 20} {quiet 20 30} {waiting 30 50}]"
	if fmt.Sprint(got) != want {
		t.Errorf("got %v, want %v", got, want)
	}
}
