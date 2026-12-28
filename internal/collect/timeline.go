package collect

import (
	"slices"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

// addSpan records what the session was doing between its last two log lines.
// state is what the earlier line left it doing.
func (fs *fileState) addSpan(state string, since time.Time, yourTurn bool) {
	until := fs.session.LastEvent
	if since.IsZero() || !until.After(since) {
		return
	}
	kind := ""
	switch {
	case state == model.StateWaiting:
		kind = "waiting"
	case state != model.StateWorking:
		return
	case until.Sub(since) <= quietAfter:
		kind = "working"
	case yourTurn: // it had stopped, and you started it again
		return
	default:
		kind = "quiet"
	}
	fs.spans = appendSpan(fs.spans, model.Span{Kind: kind, From: since.Unix(), To: until.Unix()})
}

func appendSpan(spans []model.Span, s model.Span) []model.Span {
	if n := len(spans); n > 0 && spans[n-1].Kind == s.Kind && spans[n-1].To >= s.From {
		spans[n-1].To = max(spans[n-1].To, s.To)
		return spans
	}
	return append(spans, s)
}

// merge joins two logs of one chat, so that time in both counts once.
// Where they differ, working beats waiting beats quiet.
func merge(a, b []model.Span) []model.Span {
	all := slices.Concat(a, b)
	var edges []int64
	for _, s := range all {
		edges = append(edges, s.From, s.To)
	}
	slices.Sort(edges)
	edges = slices.Compact(edges)
	var out []model.Span
	for i := 1; i < len(edges); i++ {
		for _, kind := range []string{"working", "waiting", "quiet"} {
			if slices.ContainsFunc(all, func(s model.Span) bool {
				return s.Kind == kind && s.From <= edges[i-1] && s.To >= edges[i]
			}) {
				out = appendSpan(out, model.Span{Kind: kind, From: edges[i-1], To: edges[i]})
				break
			}
		}
	}
	return out
}

// Timeline returns when each listed session and its subagents worked, up to now.
func (c *Collector) Timeline() []model.Track {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	from := now.Add(-maxAge).Unix()
	parents := c.parents()
	listed := map[string]model.Session{}
	for _, s := range c.sessions(now) {
		listed[s.ID] = s
	}
	out := []model.Track{}
	chats := map[string]int{} // where each session is in out
	for _, fs := range c.files {
		id, child := parents[fs]
		if !child {
			id = fs.session.ID
		}
		s, ok := listed[id]
		if !ok {
			continue
		}
		t := model.Track{Session: s.Harness + ":" + s.ID, Spans: []model.Span{}}
		if fs.session.Parent != "" {
			t.Subagent = fs.session.ID
		}
		for _, span := range fs.spans {
			if span.To > from {
				t.Spans = append(t.Spans, span)
			}
		}
		if kind := fs.nowDoing(&s, t.Subagent != "", now); kind != "" {
			t.Spans = appendSpan(t.Spans, model.Span{Kind: kind, From: fs.session.LastEvent.Unix(), To: now.Unix()})
		}
		if len(t.Spans) == 0 {
			continue
		}
		if t.Subagent == "" {
			if i, seen := chats[t.Session]; seen { // Command Code ran it through Claude Code
				out[i].Spans = merge(out[i].Spans, t.Spans)
				continue
			}
			chats[t.Session] = len(out)
		}
		out = append(out, t)
	}
	return out
}

// nowDoing names the stretch still running, if there is one. s is the listed session.
func (fs *fileState) nowDoing(s *model.Session, subagent bool, now time.Time) string {
	if subagent {
		if fs.session.State == model.StateWorking && !fs.task.Finished && now.Sub(fs.grewAt) < subagentFor {
			return "working"
		}
		return ""
	}
	switch {
	case s.State == model.StateWaiting:
		return "waiting"
	case fs.session.State != model.StateWorking || !isActive(s): // only its subagents are busy
		return ""
	case s.Stuck != nil && s.Stuck.Kind == "quiet":
		return "quiet"
	}
	return "working"
}

// stuck looks for the two signs that a working agent is getting nowhere.
func stuck(s *model.Session, grewAt, now time.Time) *model.Stuck {
	switch {
	case !isActive(s):
		return nil
	case s.Errors.Count >= repeats && now.Sub(s.Errors.At) < quietAfter:
		return &model.Stuck{Kind: "repeat", Count: s.Errors.Count}
	case s.Subagents == 0 && now.Sub(grewAt) > quietAfter:
		return &model.Stuck{Kind: "quiet"}
	}
	return nil
}
