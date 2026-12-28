package collect

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

// total adds up the hours that start with prefix.
func total(hours []model.HourUsage, prefix string) (u model.Usage, sessions int) {
	seen := map[string]bool{}
	for _, h := range hours {
		if strings.HasPrefix(h.Hour, prefix) {
			u.Add(h.Usage, 1)
			seen[h.Session] = true
		}
	}
	return u, len(seen)
}

func TestUsageIsSplitByHourAndModel(t *testing.T) {
	home := t.TempDir()
	const day = 24 * time.Hour
	other := func(line string) string { return strings.Replace(line, "claude-x", "claude-y", 1) }
	write(t, filepath.Join(home, ".claude/projects/p/s1.jsonl"),
		claudeUser(day, "long job"), claudeReply(day, "m1", text), claudeReply(day, "m1", text),
		claudeUser(0, "more"), claudeReply(0, "m2", text), other(claudeReply(0, "m3", text)))
	write(t, filepath.Join(home, ".commandcode/projects/p/s2.jsonl"),
		ccLine(0, "user", "", `{"type":"text","text":"go"}`),
		ccLine(0, "assistant", `"usage":{"inputTokens":7,"outputTokens":3,"costUsd":0.5},`, text))
	write(t, filepath.Join(home, ".claude/projects/p/s3.jsonl"),
		claudeUser(day, "costly"), claudeReply(day, "m1", text), claudeReply(0, "m2", text),
		`{"type":"cost-state","totalCostUSD":4}`+"\n")
	c := New(home, "goat")
	c.discover()
	hours := c.Usage()

	old, sessions := total(hours, time.Now().Add(-day).Format(hourFormat))
	if sessions != 2 || old.Output != 10 || old.Input != 220 || old.Turns != 2 || old.CostUSD != 2 {
		t.Errorf("a day ago: %+v in %d sessions", old, sessions)
	}
	now, sessions := total(hours, time.Now().Format(hourFormat))
	if sessions != 3 || now.Output != 18 || now.CostUSD != 2.5 {
		t.Errorf("now: %+v in %d sessions", now, sessions)
	}
	byModel := map[string]int64{}
	for _, h := range hours {
		byModel[h.Model] += h.Output
	}
	if byModel["claude-x"] != 20 || byModel["claude-y"] != 5 {
		t.Errorf("by model: %v", byModel)
	}
}

func TestClaudeSubagentWorkCountsTowardItsSession(t *testing.T) {
	home := t.TempDir()
	side := func(line string) string {
		return strings.ReplaceAll(strings.Replace(line, "{", `{"isSidechain":true,"sessionId":"s1",`, 1), "claude-x", "claude-y")
	}
	write(t, filepath.Join(home, ".claude/projects/p/s1.jsonl"),
		claudeUser(0, "delegate"), claudeReply(0, "m1", text), `{"type":"cost-state","totalCostUSD":4}`+"\n")
	write(t, filepath.Join(home, ".claude/projects/p/s1/subagents/agent-a.jsonl"),
		side(claudeUser(0, "do this part")), side(claudeReply(0, "m2", text)))
	// Forking a chat copies its subagent logs, still naming the original session.
	write(t, filepath.Join(home, ".claude/projects/p/s2/subagents/agent-a.jsonl"),
		side(claudeUser(0, "do this part")), side(claudeReply(0, "m2", text)))
	c := New(home, "goat")
	c.discover()

	s := only(t, c)
	if s.ID != "s1" || s.OutputTokens != 10 || s.Turns != 1 {
		t.Errorf("session: %s, %d tokens, %d turns", s.ID, s.OutputTokens, s.Turns)
	}
	cost := map[string]float64{}
	for _, h := range c.Usage() {
		if h.Session != "claude-code:s1" || h.Output != 5 && h.Output != 0 {
			t.Errorf("unexpected hour: %+v", h)
		}
		cost[h.Model] += h.CostUSD
	}
	if cost["claude-x"] != 2 || cost["claude-y"] != 2 {
		t.Errorf("cost by model: %v", cost)
	}
}
