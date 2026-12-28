package collect

import (
	"time"

	"agent-observatory/internal/model"
)

// alertWithin stops old problems from alerting when their log is first loaded.
const alertWithin = 5 * time.Minute

type Alert struct{ Title, Body string }

var harnessNames = map[string]string{
	"command-code": "Command Code", "claude-code": "Claude Code", "codex": "Codex",
}

// alerts returns one alert for each session that started needing you since the
// last call. The first call only records what already needs you.
func (c *Collector) alerts(now time.Time) []Alert {
	c.mu.Lock()
	defer c.mu.Unlock()
	needing := map[string]string{}
	var out []Alert
	sessions := c.sessions(now)
	for i := range sessions {
		s := &sessions[i]
		if !needsAttention(s, now) {
			continue
		}
		key := s.Harness + ":" + s.ID
		needing[key] = s.State
		if c.needing == nil || c.needing[key] == s.State || now.Sub(s.LastEvent) > alertWithin {
			continue
		}
		title := harnessNames[s.Harness] + " needs your answer"
		body := s.Title
		if s.State == model.StateFailed {
			title = harnessNames[s.Harness] + " failed"
			body = s.Activity + ": " + s.Title
		}
		if s.Project != "" {
			body += " (" + s.Project + ")"
		}
		out = append(out, Alert{title, body})
	}
	c.needing = needing
	return out
}
