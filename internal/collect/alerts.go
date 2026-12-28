package collect

import (
	"fmt"
	"math"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

// alertWithin stops old problems from alerting when their log is first loaded.
const alertWithin = 5 * time.Minute

// nearLimit matches "near or at limit" on the page.
const nearLimit = 80

type Alert struct{ Title, Body string }

var harnessNames = map[string]string{
	"command-code": "Command Code", "claude-code": "Claude Code", "codex": "Codex",
}

// alerts returns one alert for each session that started needing you, and each
// plan limit that came close, since the last call. The first call only records
// what is already so.
func (c *Collector) alerts(now time.Time) []Alert {
	c.mu.Lock()
	defer c.mu.Unlock()
	needing := map[string]string{}
	var out []Alert
	sessions := c.sessions(now)
	for i := range sessions {
		s := &sessions[i]
		why, title := s.State, " needs your answer"
		body, recent := s.Title, alertWithin
		switch {
		case s.State == model.StateIdle && s.Asked:
			why, title = "asked", " asked you a question"
		case s.Stuck != nil && s.Stuck.Kind == "quiet":
			why, title, recent = "quiet", " may be stuck", quietAfter+alertWithin
			body = fmt.Sprintf("No output for %.0f minutes: %s", quietAfter.Minutes(), s.Title)
		case s.Stuck != nil:
			why, title = "repeat", " may be stuck"
			body = fmt.Sprintf("The same error came back %d times: %s", s.Stuck.Count, s.Title)
		case !needsAttention(s, now):
			continue
		case s.State == model.StateFailed:
			title = " failed"
			body = s.Activity + ": " + s.Title
		}
		key := s.Harness + ":" + s.ID
		needing[key] = why
		if c.needing == nil || c.needing[key] == why || now.Sub(s.LastEvent) > recent {
			continue
		}
		if s.Project != "" {
			body += " (" + s.Project + ")"
		}
		out = append(out, Alert{harnessNames[s.Harness] + title, body})
	}
	out = append(out, c.limitAlerts(sessions, now)...)
	out = append(out, c.riskAlerts(now)...)
	c.needing = needing
	return out
}

// limitAlerts warns once per window at 80% used, and once when the pace so far
// would run out before the reset. Callers hold mu.
func (c *Collector) limitAlerts(sessions []model.Session, now time.Time) []Alert {
	limited := map[string]bool{}
	var out []Alert
	for _, sub := range c.subscriptions(sessions, now) {
		for _, w := range sub.Windows {
			if w.UsedPercent == nil {
				continue
			}
			key := sub.ID + w.Name + w.ResetsAt.Format(time.RFC3339)
			warn := func(kind, title, body string) {
				limited[key+kind] = true
				if c.needing != nil && !c.limited[key+kind] {
					out = append(out, Alert{title, body})
				}
			}
			resets := "It resets " + w.ResetsAt.Local().Format("Mon 15:04") + "."
			if *w.UsedPercent >= nearLimit {
				warn("near", fmt.Sprintf("%s has used %.0f%% of its limit", sub.Name, math.Floor(*w.UsedPercent)), "The "+w.Name+" limit. "+resets)
			} else if w.RunsOutAt != nil && w.RunsOutAt.After(now) {
				warn("pace", sub.Name+" may run out "+w.RunsOutAt.Local().Format("Mon 15:04"), "At the pace so far, for the "+w.Name+" limit. "+resets)
			}
		}
	}
	for key := range c.limited { // a pace that dips and returns is not news
		limited[key] = true
	}
	c.limited = limited
	return out
}

// riskAlerts warns about each new action that is hard to undo. Callers hold mu.
func (c *Collector) riskAlerts(now time.Time) []Alert {
	seen := map[string]int{}
	var out []Alert
	for path, fs := range c.files {
		risks := fs.session.Risks
		seen[path] = len(risks)
		if c.risky == nil {
			continue
		}
		for _, r := range risks[min(c.risky[path], len(risks)):] {
			if r.Severe && now.Sub(r.At) < alertWithin {
				out = append(out, Alert{r.Kind + " by " + harnessNames[fs.session.Harness], r.Command + " (" + fs.session.Project + ")"})
			}
		}
	}
	c.risky = seen
	return out
}
