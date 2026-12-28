package collect

import (
	"path/filepath"
	"testing"
	"time"
)

func TestDaySplitsASessionByDate(t *testing.T) {
	home := t.TempDir()
	p := filepath.Join(home, ".claude/projects/p/s1.jsonl")
	noon := time.Now()
	noon = time.Date(noon.Year(), noon.Month(), noon.Day(), 0, 0, 0, 0, time.Local)
	yesterday := time.Since(noon.Add(-12 * time.Hour)) // noon yesterday
	write(t, p, claudeUser(yesterday, "long job"), claudeReply(yesterday, "m1", text), claudeReply(yesterday, "m1", text),
		claudeUser(0, "more"), claudeReply(0, "m2", text), claudeReply(0, "m3", text))
	write(t, filepath.Join(home, ".commandcode/projects/p/s2.jsonl"),
		`{"type":"session","timestamp":"`+ts(0)+`","cwd":"/w/api"}`+"\n",
		ccLine(0, "user", "", `{"type":"text","text":"go"}`),
		ccLine(0, "assistant", `"usage":{"inputTokens":7,"outputTokens":3,"costUsd":0.5},`, text))
	write(t, filepath.Join(home, ".claude/projects/p/s3.jsonl"),
		claudeUser(yesterday, "costly"), claudeReply(yesterday, "m1", text), claudeReply(0, "m2", text),
		`{"type":"cost-state","totalCostUSD":4}`+"\n")
	c := New(home, "goat")
	c.discover()

	old := c.Day(noon.Add(-12 * time.Hour).Format(dateFormat))
	if old.Sessions != 2 || old.Usage.Output != 10 || old.Usage.Input != 220 || old.Usage.Turns != 2 || old.Usage.CostUSD != 2 {
		t.Errorf("yesterday: %+v", old)
	}
	today := c.Day(time.Now().Format(dateFormat))
	if today.Sessions != 3 || today.Usage.Output != 18 || today.Usage.CostUSD != 2.5 || today.CostMissing != 1 {
		t.Errorf("today: %+v", today)
	}
	if len(today.Projects) != 2 || today.Projects[0].Name != "shop" || today.Projects[1].Usage.CostUSD != 0.5 {
		t.Errorf("projects: %+v", today.Projects)
	}
	if none := c.Day("2001-01-01"); none.Sessions != 0 || none.Projects == nil {
		t.Errorf("empty day: %+v", none)
	}
}
