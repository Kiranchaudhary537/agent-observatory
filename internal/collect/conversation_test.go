package collect

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConversationPagesLoseNothing(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "projects", "p")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	total := 700
	for i := range total {
		pad := ""
		if i%90 == 7 {
			pad = strings.Repeat("x", 1<<20) // a line longer than one read
		}
		fmt.Fprintf(&b, `{"type":"user","timestamp":%q,"cwd":"/","pad":%q,"message":{"content":"Message %d needle%d"}}`+"\n",
			time.Now().Add(time.Duration(i-total)*time.Second).UTC().Format(time.RFC3339Nano), pad, i, i)
	}
	path := filepath.Join(dir, "s1.jsonl")
	if err := os.WriteFile(path, []byte(b.String()+`{"type":"user","mess`), 0o644); err != nil {
		t.Fatal(err)
	}
	c := New(home, "goat")
	c.discover()

	var back []string
	for before := int64(1) << 62; ; {
		p, err := c.Conversation("claude-code", "s1", 0, before)
		if err != nil {
			t.Fatal(err)
		}
		var texts []string
		for _, m := range p.Messages {
			texts = append(texts, m.Text)
		}
		back = append(texts, back...)
		if p.From == 0 {
			break
		}
		before = p.From
	}
	var forward []string
	for from := int64(0); ; {
		p, err := c.Conversation("claude-code", "s1", from, -1)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range p.Messages {
			forward = append(forward, m.Text)
		}
		from = p.To
		if p.End {
			break
		}
	}
	for name, got := range map[string][]string{"backwards": back, "forwards": forward} {
		if len(got) != total {
			t.Fatalf("%s: %d messages, want %d", name, len(got), total)
		}
		for i, text := range got {
			if text != fmt.Sprintf("Message %d needle%d", i, i) {
				t.Fatalf("%s: message %d is %q", name, i, text)
			}
		}
	}

	found := c.Search("NEEDLE411 message", nil)
	if len(found) != 1 || !strings.Contains(found[0].Text, "Message 411") {
		t.Fatalf("search: %+v", found)
	}
	if p, _ := c.Conversation("claude-code", "s1", found[0].Offset, -1); p.Messages[0].Text != "Message 411 needle411" {
		t.Errorf("the match opens at %q", p.Messages[0].Text)
	}
	if _, err := c.Conversation("claude-code", "../../etc/passwd", 0, 0); err == nil {
		t.Error("read a path that is not a session")
	}
}

func TestPromptsShareTheWholeCost(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "projects", "p")
	sub := filepath.Join(dir, "s1", "subagents")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	at := func(sec int) string {
		return time.Now().Add(time.Duration(sec-600) * time.Second).UTC().Format(time.RFC3339Nano)
	}
	write := func(path string, lines ...string) {
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	reply := func(sec int, id string, out int) string {
		return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":%q,"model":"m","stop_reason":"end_turn","usage":{"output_tokens":%d},"content":[{"type":"text","text":"ok"}]}}`, at(sec), id, out)
	}
	write(filepath.Join(dir, "s1.jsonl"),
		fmt.Sprintf(`{"type":"user","timestamp":%q,"cwd":"/","message":{"content":"First"}}`, at(0)), reply(10, "a", 100), reply(11, "a", 100),
		fmt.Sprintf(`{"type":"attachment","timestamp":%q,"attachment":{"type":"queued_command","origin":{"kind":"human"},"prompt":"Second"}}`, at(20)), reply(30, "b", 200),
		`{"type":"cost-state","totalCostUSD":6}`)
	write(filepath.Join(sub, "agent-x.jsonl"), fmt.Sprintf(`{"type":"user","isSidechain":true,"sessionId":"s1","timestamp":%q,"message":{"content":"Help"}}`, at(25)),
		strings.Replace(reply(28, "c", 300), `{"type"`, `{"isSidechain":true,"sessionId":"s1","type"`, 1))
	c := New(home, "goat")
	c.discover()
	p := c.Prompts()
	if len(p) != 2 || p[0].Text != "Second" || p[1].Text != "First" {
		t.Fatalf("prompts: %+v", p)
	}
	if p[1].CostUSD != 1 || p[0].CostUSD != 5 || p[0].Agents != 1 || p[0].Output != 500 {
		t.Errorf("shares: %+v", p)
	}
}
