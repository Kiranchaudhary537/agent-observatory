package collect

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

type agentTask struct {
	Description string `json:"description"`
	Type        string `json:"agentType"`
	Finished    bool   `json:"finished"`
}

// desktop is what the Claude app records about its chats. It names each one
// "local_…", and one of its chats can move through several session IDs.
type desktop struct {
	mod     map[string]time.Time
	chats   map[string]chat   // by file
	session map[string]string // app ID to session ID
	app     map[string]string // session ID to app ID
}

type chat struct {
	ID       string   `json:"sessionId"`
	Session  string   `json:"cliSessionId"`
	Previous []string `json:"priorCliSessionIds"`
	Spawned  struct {
		From string `json:"sessionId"`
	} `json:"spawnedFrom"`
}

func (c *Collector) refreshDesktop() {
	paths, _ := filepath.Glob(filepath.Join(c.home, "Library/Application Support/Claude/claude-code-sessions/*/*/local_*.json"))
	c.mu.Lock()
	old := c.desktop
	c.mu.Unlock()
	d := desktop{map[string]time.Time{}, map[string]chat{}, map[string]string{}, map[string]string{}}
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		ch, known := old.chats[p]
		if !known || !old.mod[p].Equal(info.ModTime()) {
			b, err := os.ReadFile(p)
			var fresh chat
			if err == nil && json.Unmarshal(b, &fresh) == nil {
				ch = fresh
			}
		}
		d.mod[p], d.chats[p] = info.ModTime(), ch
		if ch.ID == "" || ch.Session == "" {
			continue
		}
		d.session[ch.ID] = ch.Session
		for _, id := range append(ch.Previous, ch.Session) {
			d.app[id] = ch.ID
		}
	}
	c.mu.Lock()
	c.desktop = d
	c.mu.Unlock()
}

// open says how to get back to a session. Callers hold mu.
func (c *Collector) open(s *model.Session) *model.Open {
	o := &model.Open{}
	id := url.QueryEscape(s.ID)
	command := ""
	switch s.Harness {
	case "claude-code":
		command = "claude --resume "
		switch app := c.desktop.app[s.ID]; {
		case app != "" && c.desktop.session[app] == s.ID:
			o.App, o.URL = "Claude app", "claude://code/continue?session="+url.QueryEscape(app)
		case s.Entrypoint == "claude-vscode":
			o.App, o.URL = "VS Code", "vscode://anthropic.claude-code/open?session="+id
		}
		if _, running := c.running[s.ID]; running { // two copies would write to one chat
			command = ""
			if o.URL == "" {
				o.Note = "This chat is open in a terminal window. Switch to that window to answer it."
			}
		}
	case "codex":
		command = "codex resume "
		if s.Entrypoint == "codex_vscode" {
			o.App, o.URL = "VS Code", "vscode://openai.chatgpt/local/"+id
		}
	case "command-code":
		command = "command-code --resume "
	}
	if command != "" {
		o.Command = command + quote(s.ID)
		if dir := resumeFrom(s); dir != "" {
			o.Command = "cd " + quote(dir) + " && " + o.Command
		}
	}
	return o
}

// quote makes text one plain word for the shell, whatever it contains.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Network returns the subagents of the listed sessions and how those sessions connect.
func (c *Collector) Network() model.Network {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	parents := c.parents()
	listed, titles := map[string]string{}, map[string][]string{}
	for _, s := range c.sessions(now) {
		listed[s.ID] = s.Harness + ":" + s.ID
		titles[s.Title] = append(titles[s.Title], s.ID)
	}
	forks := map[string]string{}
	for _, fs := range c.files {
		if fs.session.ForkedFrom != "" {
			forks[fs.session.ID] = fs.session.ForkedFrom
		}
	}
	n := model.Network{Subagents: []model.Subagent{}, Links: []model.Link{}}
	links := map[[3]string]*model.Link{}
	link := func(from, to, kind string, at time.Time) {
		a, b := listed[from], listed[to]
		if a == "" || b == "" || a == b {
			return
		}
		k := [3]string{a, b, kind}
		if links[k] == nil {
			links[k] = &model.Link{From: a, To: b, Kind: kind}
		}
		links[k].Count++
		links[k].Last = later(links[k].Last, at)
	}
	for _, fs := range c.files {
		s := &fs.session
		if s.Parent != "" {
			if parent := listed[parents[fs]]; parent != "" {
				n.Subagents = append(n.Subagents, fs.subagent(parent, now))
			}
			continue
		}
		// A fork you never used is hidden, so join its own forks to what it came from.
		from := s.ForkedFrom
		for i := 0; from != "" && listed[from] == "" && i < 20; i++ {
			from = forks[from]
		}
		link(from, s.ID, "fork", s.Started)
		for _, p := range s.Peers {
			from := c.desktop.session[p.From]
			if from == "" {
				from = titled(titles, p.Name)
			}
			link(from, s.ID, "message", p.At)
		}
	}
	for _, ch := range c.desktop.chats {
		if ch.Spawned.From != "" {
			link(c.desktop.session[ch.Spawned.From], ch.Session, "started", time.Time{})
		}
	}
	for _, l := range links {
		n.Links = append(n.Links, *l)
	}
	sort.Slice(n.Subagents, func(i, j int) bool {
		a, b := &n.Subagents[i], &n.Subagents[j]
		if !a.Started.Equal(b.Started) {
			return a.Started.Before(b.Started)
		}
		return a.ID < b.ID
	})
	sort.Slice(n.Links, func(i, j int) bool {
		a, b := &n.Links[i], &n.Links[j]
		return a.From+a.To+a.Kind < b.From+b.To+b.Kind
	})
	return n
}

// titled finds the one session with this title, which the sender may have cut
// short. Two candidates are no answer.
func titled(titles map[string][]string, name string) string {
	if name == "" {
		return ""
	}
	if ids := titles[name]; len(ids) == 1 {
		return ids[0]
	}
	start, cut := strings.CutSuffix(name, "…")
	found := ""
	for title, ids := range titles {
		if cut && start != "" && strings.HasPrefix(title, start) {
			if found != "" || len(ids) > 1 {
				return ""
			}
			found = ids[0]
		}
	}
	return found
}

func (fs *fileState) subagent(parent string, now time.Time) model.Subagent {
	s := &fs.session
	if s.Harness == "claude-code" && !fs.task.Finished {
		if b, err := os.ReadFile(strings.TrimSuffix(fs.path, ".jsonl") + ".meta.json"); err == nil {
			_ = json.Unmarshal(b, &fs.task)
		}
	}
	a := model.Subagent{
		ID: s.ID, Session: parent, Task: fs.task.Description, Type: fs.task.Type, Model: s.Model,
		Started: s.Started, LastEvent: s.LastEvent, Output: s.OutputTokens,
	}
	if a.Task == "" {
		a.Task = s.Title
	}
	if a.Task == "" {
		a.Task = "Task not recorded"
	}
	switch {
	case s.State == model.StateFailed:
		a.State = model.StateFailed
	case fs.task.Finished || s.State == model.StateIdle || s.State == model.StateFinished:
		a.State = model.StateFinished
	case now.Sub(fs.grewAt) < subagentFor:
		a.State = model.StateRunning
	default:
		a.State = model.StateUnknown // went quiet without saying it finished
	}
	return a
}
