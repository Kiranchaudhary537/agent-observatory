package collect

import (
	"sort"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

const hourFormat = "2006-01-02T15"

type hourKey struct{ hour, model string }

func usageOf(s *model.Session) model.Usage {
	return model.Usage{Input: s.InputTokens, Output: s.OutputTokens, Cached: s.CacheTokens, CostUSD: s.CostUSD, Turns: s.Turns}
}

// addUsage credits what one log line added to the session to that line's hour and model.
func (fs *fileState) addUsage(before model.Usage) {
	added := usageOf(&fs.session)
	added.Add(before, -1)
	if added == (model.Usage{}) || fs.session.LastEvent.IsZero() {
		return
	}
	key := hourKey{fs.session.LastEvent.Local().Format(hourFormat), fs.session.Model}
	total := fs.hours[key]
	total.Add(added, 1)
	fs.hours[key] = total
}

// Usage returns what each listed session used, by local hour and model. Work
// done for a session by another log, such as a subagent's, is credited to it.
func (c *Collector) Usage() []model.HourUsage {
	c.mu.Lock()
	defer c.mu.Unlock()
	parents := c.parents()
	listed := map[string]string{} // session ID to key
	for _, s := range c.sessions(time.Now()) {
		listed[s.ID] = s.Harness + ":" + s.ID
	}
	from := time.Now().Add(-maxAge).Format(hourFormat)
	type cell struct{ session, hour, model string }
	cells := map[cell]model.Usage{}
	claude := map[string]model.Usage{} // each session's whole use, subagents included
	for _, fs := range c.files {
		if s := &fs.session; s.Harness == "claude-code" {
			id, child := parents[fs]
			if !child {
				id = s.ID
			}
			total := claude[id]
			total.Add(usageOf(s), 1)
			claude[id] = total
		}
	}
	for _, fs := range c.files {
		s := &fs.session
		id, child := parents[fs]
		if !child {
			id = s.ID
		}
		session, ok := listed[id]
		if !ok {
			continue
		}
		for key, u := range fs.hours {
			if key.hour < from {
				continue
			}
			// Claude logs a session's running cost late, often on another day, so
			// spread it over the hours by how much it and its subagents wrote in each.
			if all := claude[id]; s.Harness == "claude-code" && all.Output > 0 {
				u.CostUSD = all.CostUSD * float64(u.Output) / float64(all.Output)
			}
			if child {
				u.Turns = 0 // the listed session already counts your message
			}
			at := cell{session, key.hour, key.model}
			total := cells[at]
			total.Add(u, 1)
			cells[at] = total
		}
	}
	out := make([]model.HourUsage, 0, len(cells))
	for at, u := range cells {
		if u != (model.Usage{}) {
			out = append(out, model.HourUsage{Session: at.session, Hour: at.hour, Model: at.model, Usage: u})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Hour != b.Hour {
			return a.Hour < b.Hour
		}
		if a.Session != b.Session {
			return a.Session < b.Session
		}
		return a.Model < b.Model
	})
	return out
}
