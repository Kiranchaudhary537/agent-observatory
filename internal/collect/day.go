package collect

import (
	"sort"
	"time"

	"agent-observatory/internal/model"
)

const dateFormat = "2006-01-02"

func usageOf(s *model.Session) model.Usage {
	return model.Usage{Input: s.InputTokens, Output: s.OutputTokens, Cached: s.CacheTokens, CostUSD: s.CostUSD, Turns: s.Turns}
}

// addUsage credits what one log line added to the session to that line's day.
func (fs *fileState) addUsage(before model.Usage) {
	added := usageOf(&fs.session)
	added.Add(before, -1)
	if added == (model.Usage{}) || fs.session.LastEvent.IsZero() {
		return
	}
	day := fs.session.LastEvent.Local().Format(dateFormat)
	total := fs.days[day]
	total.Add(added, 1)
	fs.days[day] = total
}

// Day summarizes one local calendar day, grouped by project.
func (c *Collector) Day(date string) model.Day {
	c.mu.Lock()
	defer c.mu.Unlock()
	day := model.Day{Date: date, Projects: []model.ProjectDay{}}
	byProject := map[string]*model.ProjectDay{}
	project := func(name string) *model.ProjectDay {
		if name == "" {
			name = "Unknown project"
		}
		if byProject[name] == nil {
			byProject[name] = &model.ProjectDay{Name: name, Sessions: []model.DaySession{}}
		}
		return byProject[name]
	}
	add := func(p *model.ProjectDay, s *model.Session, u model.Usage) {
		p.Usage.Add(u, 1)
		day.Usage.Add(u, 1)
		// Command Code logs a cost for every reply; the others often log none.
		if s.CostUSD == 0 && s.Harness != "command-code" && u.Input+u.Output > 0 {
			p.CostMissing++
			day.CostMissing++
		}
	}

	settled := map[string]model.Session{}
	for _, s := range c.sessions(time.Now()) {
		settled[s.Harness+":"+s.ID] = s
	}
	for _, fs := range c.files {
		u, ok := fs.days[date]
		if !ok {
			continue
		}
		// Claude logs a session's running cost late, often on another day, so
		// spread it over the days by how much the agent wrote on each.
		if s := &fs.session; s.Harness == "claude-code" && s.OutputTokens > 0 {
			u.CostUSD = s.CostUSD * float64(u.Output) / float64(s.OutputTokens)
		}
		if fs.session.Parent != "" { // a Codex subagent: count its usage, not a session
			u.Turns = 0
			add(project(fs.session.Project), &fs.session, u)
			continue
		}
		s, ok := settled[fs.session.Harness+":"+fs.session.ID]
		if !ok {
			continue
		}
		p := project(s.Project)
		add(p, &s, u)
		day.Sessions++
		if s.State == model.StateFinished && s.LastEvent.Local().Format(dateFormat) == date {
			day.Finished++
		}
		p.Sessions = append(p.Sessions, model.DaySession{
			ID: s.ID, Harness: s.Harness, Title: s.Title, State: s.State, Usage: u,
		})
	}
	for _, p := range byProject {
		sort.Slice(p.Sessions, func(i, j int) bool {
			a, b := p.Sessions[i], p.Sessions[j]
			if a.Usage.Output != b.Usage.Output {
				return a.Usage.Output > b.Usage.Output
			}
			return a.ID < b.ID
		})
		day.Projects = append(day.Projects, *p)
	}
	sort.Slice(day.Projects, func(i, j int) bool {
		a, b := day.Projects[i], day.Projects[j]
		if a.Usage.Output != b.Usage.Output {
			return a.Usage.Output > b.Usage.Output
		}
		return a.Name < b.Name
	})
	return day
}
