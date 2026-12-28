package collect

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/adapters"
	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

type reading struct {
	at      time.Time
	plan    string
	windows []model.QuotaWindow
}

type quotas struct {
	claude     reading
	claudeMod  time.Time
	codex      reading
	codexScans time.Time // logs older than this were already searched
}

func (c *Collector) refreshQuotas() {
	c.mu.Lock()
	q := c.quotas
	c.mu.Unlock()
	before := [2]time.Time{q.claude.at, q.codex.at}

	claudeCfg := filepath.Join(c.home, ".claude.json")
	if info, err := os.Stat(claudeCfg); err == nil && !info.ModTime().Equal(q.claudeMod) {
		if r, ok := readClaudeQuota(claudeCfg); ok {
			q.claude, q.claudeMod = r, info.ModTime()
		}
	}

	scanStart := time.Now()
	type log struct {
		path string
		mod  time.Time
	}
	var logs []log
	for _, p := range (adapters.Codex{Root: filepath.Join(c.home, ".codex")}).Files() {
		if info, err := os.Stat(p); err == nil && !info.ModTime().Before(q.codexScans) {
			logs = append(logs, log{p, info.ModTime()})
		}
	}
	sort.Slice(logs, func(i, j int) bool { return logs[i].mod.After(logs[j].mod) })
	for _, l := range logs {
		if r, ok := readCodexQuota(l.path); ok {
			if r.at.After(q.codex.at) {
				q.codex = r
			}
			break
		}
	}
	q.codexScans = scanStart

	c.mu.Lock()
	c.quotas = q
	if before != [2]time.Time{q.claude.at, q.codex.at} {
		c.version++
	}
	c.mu.Unlock()
}

// readClaudeQuota decodes only the usage cache. The same file holds account
// details, which are never decoded or kept.
func readClaudeQuota(path string) (reading, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return reading{}, false
	}
	type window struct {
		Used     *float64  `json:"utilization"`
		ResetsAt time.Time `json:"resets_at"`
	}
	var cfg struct {
		Cache struct {
			FetchedAtMs int64 `json:"fetchedAtMs"`
			Utilization struct {
				FiveHour *window `json:"five_hour"`
				SevenDay *window `json:"seven_day"`
			} `json:"utilization"`
		} `json:"cachedUsageUtilization"`
	}
	if json.Unmarshal(b, &cfg) != nil || cfg.Cache.FetchedAtMs == 0 {
		return reading{}, false
	}
	r := reading{at: time.UnixMilli(cfg.Cache.FetchedAtMs)}
	add := func(name string, length time.Duration, w *window) {
		if w != nil && w.Used != nil {
			r.windows = append(r.windows, model.QuotaWindow{Name: name, UsedPercent: w.Used, ResetsAt: &w.ResetsAt, Length: length})
		}
	}
	add("5 hours", 5*time.Hour, cfg.Cache.Utilization.FiveHour)
	add("7 days", 7*24*time.Hour, cfg.Cache.Utilization.SevenDay)
	return r, len(r.windows) > 0
}

// readCodexQuota finds the last non-empty rate limit in the tail of a log.
// Codex writes null windows when it has no reading; those are not "0% used".
func readCodexQuota(path string) (reading, bool) {
	f, err := os.Open(path)
	if err != nil {
		return reading{}, false
	}
	defer f.Close()
	// shortcut: reads the last 1 MB only; scan the whole file if readings get missed.
	const tail = 1 << 20
	if info, err := f.Stat(); err == nil && info.Size() > tail {
		_, _ = f.Seek(-tail, io.SeekEnd)
	}
	type window struct {
		Used     float64 `json:"used_percent"`
		Minutes  int     `json:"window_minutes"`
		ResetsAt int64   `json:"resets_at"`
	}
	var last reading
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			break
		}
		if !bytes.Contains(line, []byte(`"rate_limits"`)) {
			continue
		}
		var e struct {
			Time    time.Time `json:"timestamp"`
			Payload struct {
				Limits struct {
					Plan      string  `json:"plan_type"`
					Primary   *window `json:"primary"`
					Secondary *window `json:"secondary"`
				} `json:"rate_limits"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		var ws []model.QuotaWindow
		for _, w := range []*window{e.Payload.Limits.Primary, e.Payload.Limits.Secondary} {
			if w != nil {
				reset := time.Unix(w.ResetsAt, 0)
				ws = append(ws, model.QuotaWindow{Name: windowName(w.Minutes), UsedPercent: &w.Used, ResetsAt: &reset, Length: time.Duration(w.Minutes) * time.Minute})
			}
		}
		if len(ws) > 0 {
			last = reading{e.Time, e.Payload.Limits.Plan, ws}
		}
	}
	return last, len(last.windows) > 0
}

func windowName(minutes int) string {
	switch {
	case minutes >= 2*24*60:
		return fmt.Sprintf("%d days", minutes/(24*60))
	case minutes >= 60:
		return fmt.Sprintf("%d hours", minutes/60)
	}
	return "Current window"
}

// subscriptions describes each plan. Callers hold mu.
func (c *Collector) subscriptions(sessions []model.Session, now time.Time) []model.Subscription {
	subs := []model.Subscription{
		{ID: "command-code", Name: "Command Code", Plan: strings.ToUpper(c.plan)},
		{ID: "claude-code", Name: "Claude Code"},
		{ID: "codex", Name: "Codex", Plan: c.quotas.codex.plan},
	}
	readings := map[string]reading{"claude-code": c.quotas.claude, "codex": c.quotas.codex}
	roots := map[string]string{
		"command-code": ".commandcode", "claude-code": ".claude", "codex": ".codex",
	}
	recent := append([]model.Session(nil), sessions...)
	sort.Slice(recent, func(i, j int) bool { return recent[i].LastEvent.After(recent[j].LastEvent) })

	for i := range subs {
		sub := &subs[i]
		sub.State = "ok"
		if _, err := os.Stat(filepath.Join(c.home, roots[sub.ID])); err != nil {
			sub.State, sub.Detail = "missing", "Not installed on this Mac"
			continue
		}

		var noCredits, replied time.Time
		used := map[string]bool{}
		for j := range recent {
			s := &recent[j]
			if s.Harness != sub.ID {
				continue
			}
			if isActive(s) {
				sub.Active++
			}
			if s.Model != "" && !used[s.Model] && len(sub.Models) < 3 {
				used[s.Model] = true
				sub.Models = append(sub.Models, s.Model)
			}
			noCredits, replied = later(noCredits, s.NoCreditsAt), later(replied, s.RepliedAt)
		}
		if noCredits.After(replied) {
			sub.State, sub.Detail, sub.ReadAt = "blocked", "Out of credits", &noCredits
			continue
		}

		r := readings[sub.ID]
		if len(r.windows) == 0 {
			sub.Detail = "Does not record its usage limit locally"
			continue
		}
		sub.ReadAt = &r.at
		for _, w := range r.windows {
			if w.ResetsAt.Before(now) {
				w.UsedPercent = nil
			} else if *w.UsedPercent >= 100 {
				sub.State, sub.Detail = "blocked", "Limit reached"
			} else {
				forecast(&w, r.at)
			}
			sub.Windows = append(sub.Windows, w)
		}
	}
	return subs
}

// forecast extends the average pace from the start of the window to the reading.
// Early or tiny readings say too little, so they get no forecast.
func forecast(w *model.QuotaWindow, readAt time.Time) {
	if w.Length <= 0 {
		return
	}
	start := w.ResetsAt.Add(-w.Length)
	w.StartsAt = &start
	elapsed, used := readAt.Sub(start), *w.UsedPercent
	if elapsed < w.Length/20 || used < 5 {
		return
	}
	end := used * float64(w.Length) / float64(elapsed)
	if end <= 100 {
		w.EndPercent = &end
		return
	}
	out := start.Add(time.Duration(float64(elapsed) * 100 / used))
	w.RunsOutAt = &out
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
