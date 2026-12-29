package collect

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/adapters"
	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

const (
	pollInterval     = 2 * time.Second
	discoverInterval = 30 * time.Second
	maxAge           = 14 * 24 * time.Hour

	growingFor     = 15 * time.Second // written this recently counts as running
	subagentFor    = 60 * time.Second // subagent logs grow in bursts
	idleAfter      = 10 * time.Minute
	finishedAfter  = 30 * time.Minute
	quietAfter     = 15 * time.Minute // few commands run this long without a word
	repeats        = 3                // the same error this often is a loop
	attentionUntil = 24 * time.Hour
)

type adapter interface {
	Name() string
	Files() []string
	Parse(s *model.Session, line []byte)
}

type fileState struct {
	adapter adapter
	path    string
	session model.Session
	size    int64     // size when last read
	offset  int64     // end of the last complete line
	grewAt  time.Time // last write
	subs    int       // Claude subagents writing now
	hours   map[hourKey]model.Usage
	spans   []model.Span
	task    agentTask // what a Claude subagent was asked to do
	prompts []model.Prompt
}

// Collector is filled by the single Run goroutine. mu guards everything below
// it, because HTTP handlers read while Run writes.
type Collector struct {
	git      gitLog
	home     string
	plan     string
	adapters []adapter

	// Notify, if set before Run, is called when a session starts needing you.
	Notify func(Alert)

	mu          sync.Mutex
	files       map[string]*fileState
	codexTitles map[string]string
	quotas      quotas
	running     map[string]process // Claude Code, by session
	desktop     desktop            // the Claude app's own list of its chats
	limited     map[string]bool    // plan limits already alerted
	version     uint64
	loaded      bool
	needing     map[string]string // sessions already alerted, by state
	risky       map[string]int    // severe actions already alerted, by log
	hidden      hiddenCache
	packages    packageCache
	app         appCache
}

func New(home, plan string) *Collector {
	return &Collector{
		home:  home,
		plan:  plan,
		files: map[string]*fileState{},
		adapters: []adapter{
			adapters.CommandCode{Root: filepath.Join(home, ".commandcode", "projects")},
			adapters.Claude{Root: filepath.Join(home, ".claude", "projects")},
			adapters.Codex{Root: filepath.Join(home, ".codex")},
		},
	}
}

func (c *Collector) Run(stop <-chan struct{}) {
	c.discover()
	c.mu.Lock()
	c.loaded = true
	c.version++
	c.mu.Unlock()
	c.alerts(time.Now()) // what is already waiting at startup stays silent
	debug.FreeOSMemory() // the first full read leaves a large heap behind

	poll := time.NewTicker(pollInterval)
	disc := time.NewTicker(discoverInterval)
	defer poll.Stop()
	defer disc.Stop()
	for {
		select {
		case <-stop:
			return
		case <-poll.C:
			c.poll()
		case <-disc.C:
			c.discover()
		}
		for _, a := range c.alerts(time.Now()) {
			if c.Notify != nil {
				go c.Notify(a)
			}
		}
	}
}

// Version changes whenever a log or quota reading changes.
func (c *Collector) Version() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.version
}

func (c *Collector) discover() {
	titles := adapters.ReadCodexTitles(filepath.Join(c.home, ".codex", "session_index.jsonl"))
	c.mu.Lock()
	c.codexTitles = titles
	c.refreshRunning()
	c.mu.Unlock()

	c.refreshQuotas()
	c.refreshDesktop()

	cutoff := time.Now().Add(-maxAge)
	for _, a := range c.adapters {
		for _, p := range a.Files() {
			info, err := os.Stat(p)
			if err != nil || info.ModTime().Before(cutoff) {
				continue
			}
			c.mu.Lock()
			if c.files[p] == nil {
				c.add(a, p, info)
			}
			c.mu.Unlock()
		}
	}
}

// add starts reading a log. Callers hold mu.
func (c *Collector) add(a adapter, path string, info os.FileInfo) {
	fs := &fileState{adapter: a, path: path}
	fs.reset()
	c.files[path] = fs
	fs.read(info)
	c.version++
}

func (c *Collector) poll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshRunning()
	c.addOpen()
	now := time.Now()
	for path, fs := range c.files {
		info, err := os.Stat(path)
		if err != nil || now.Sub(info.ModTime()) > maxAge && !c.isOpen(fs) {
			delete(c.files, path)
			c.version++
			continue
		}
		if info.Size() < fs.size {
			fs.reset()
		}
		if info.Size() != fs.size {
			fs.read(info)
			c.version++
		}
		if n := fs.activeSubagents(now); n != fs.subs {
			fs.subs = n
			c.version++
		}
	}
}

func (fs *fileState) reset() {
	fs.size, fs.offset = 0, 0
	fs.hours, fs.spans, fs.prompts = map[hourKey]model.Usage{}, nil, nil
	fs.session = model.Session{
		// Codex replaces this with the ID in its header line.
		ID:      strings.TrimSuffix(filepath.Base(fs.path), ".jsonl"),
		Harness: fs.adapter.Name(),
		State:   model.StateUnknown, StateBasis: model.BasisInferred,
	}
}

// read parses the complete lines added since the last read. A line still being
// written stays unread until its newline arrives.
func (fs *fileState) read(info os.FileInfo) {
	f, err := os.Open(fs.path)
	if err != nil {
		return
	}
	defer f.Close()
	if _, err := f.Seek(fs.offset, io.SeekStart); err != nil {
		return
	}
	fs.size, fs.grewAt = info.Size(), info.ModTime()
	r := bufio.NewReaderSize(f, 64<<10)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			break
		}
		start := fs.offset
		fs.offset += int64(len(line))
		before, midTurn, steps := usageOf(&fs.session), fs.session.MidTurn, fs.session.Steps
		state, since, wasIn := fs.session.State, fs.session.LastEvent, fs.session.CWD
		fs.adapter.Parse(&fs.session, line)
		if cwd := fs.session.CWD; cwd != "" && cwd != wasIn && logFolder(cwd) == filepath.Base(filepath.Dir(fs.path)) {
			fs.session.Folder = cwd
		}
		fs.addSpan(state, since, fs.session.Turns > before.Turns && fs.session.MidTurn == midTurn)
		fs.addUsage(before)
		fs.addPrompt(before, steps, start)
	}
	if cc, ok := fs.adapter.(adapters.CommandCode); ok && (fs.session.Title == "" || fs.session.GoalDerived) {
		if title := cc.ReadTitle(fs.path); title != "" {
			fs.session.Title, fs.session.GoalDerived = title, false
		}
	}
}

// logFolder is how Claude Code names the folder of logs for work in dir. It
// resumes a chat only from the folder its log is filed under.
func logFolder(dir string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, dir)
}

// resumeFrom returns the folder to continue a session in.
func resumeFrom(s *model.Session) string {
	if s.Folder != "" {
		return s.Folder
	}
	return s.CWD
}

func (fs *fileState) activeSubagents(now time.Time) int {
	if _, ok := fs.adapter.(adapters.Claude); !ok || now.Sub(fs.grewAt) > attentionUntil {
		return 0
	}
	n := 0
	logs, _ := filepath.Glob(filepath.Join(strings.TrimSuffix(fs.path, ".jsonl"), "subagents", "*.jsonl"))
	for _, p := range logs {
		if info, err := os.Stat(p); err == nil && now.Sub(info.ModTime()) < subagentFor {
			n++
		}
	}
	return n
}

// settle turns the state left by the last log line into the state right now.
func settle(s *model.Session, grewAt, now time.Time) {
	age := now.Sub(s.LastEvent)
	switch s.State {
	case model.StateWorking:
		if s.Subagents > 0 || now.Sub(grewAt) < growingFor {
			s.State, s.StateBasis = model.StateRunning, model.BasisObserved
		} else if age > idleAfter {
			s.Set(model.StateIdle, model.BasisInferred, "Stopped mid-task")
		}
	case model.StateWaiting:
		if age > attentionUntil {
			s.Set(model.StateIdle, model.BasisInferred, "Question never answered")
		}
	case model.StateIdle:
		if s.Subagents > 0 {
			s.Set(model.StateRunning, model.BasisObserved, "Subagents working")
		} else if age > finishedAfter && s.StateBasis == model.BasisInferred {
			s.Set(model.StateFinished, model.BasisInferred, "Replied, no activity since")
		}
	}
}

func needsAttention(s *model.Session, now time.Time) bool {
	return s.State == model.StateWaiting ||
		s.State == model.StateFailed && now.Sub(s.LastEvent) < attentionUntil
}

func isActive(s *model.Session) bool {
	return s.State == model.StateRunning || s.State == model.StateWorking
}

// Session returns one session with its activity timeline.
func (c *Collector) Session(harness, id string) (model.Session, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	listed := map[string]string{}
	for _, s := range c.sessions(now) {
		listed[s.ID] = s.Harness + ":" + s.ID
		if s.Harness == harness && s.ID == id {
			s.Events = append([]model.Event(nil), s.Events...)
			s.Open = c.open(&s)
			return s, true
		}
	}
	parents := c.parents()
	for _, fs := range c.files {
		parent := listed[parents[fs]]
		if fs.session.Harness != harness || fs.session.ID != id || fs.session.Parent == "" || parent == "" {
			continue
		}
		s, a := fs.session, fs.subagent(parent, now)
		s.Events = append([]model.Event(nil), s.Events...)
		s.Title, s.GoalDerived, s.State, s.Of, s.Kind = a.Task, false, a.State, parent, a.Type
		return s, true
	}
	return model.Session{}, false
}

// parents maps each log that belongs to another session to that session's ID.
// Callers hold mu.
func (c *Collector) parents() map[*fileState]string {
	commandCode := map[string]bool{}
	for _, fs := range c.files {
		if fs.session.Harness == "command-code" && len(fs.session.Events) > 0 {
			commandCode[fs.session.ID] = true
		}
	}
	out := map[*fileState]string{}
	for _, fs := range c.files {
		s := &fs.session
		if s.Harness == "claude-code" && s.Parent != "" && !strings.Contains(fs.path, s.Parent) {
			out[fs] = fs.path // a fork's copy of another session's subagent log: belongs to no session
		} else if s.Parent != "" {
			out[fs] = s.Parent
		} else if s.Harness == "claude-code" && commandCode[s.ID] {
			out[fs] = s.ID // Command Code ran this chat through Claude Code, under the same ID
		}
	}
	return out
}

// sessions returns settled copies of the top-level sessions. Callers hold mu.
func (c *Collector) sessions(now time.Time) []model.Session {
	children := map[string]int{}
	helped := map[string]model.Usage{} // what other logs used for a session
	parents := c.parents()
	var top []*fileState
	for _, fs := range c.files {
		if id := parents[fs]; id != "" {
			total := helped[id]
			total.Add(usageOf(&fs.session), 1)
			helped[id] = total
		}
		switch {
		case len(fs.session.Events) == 0 && !c.isOpen(fs): // opened but never used
		case parents[fs] == "":
			top = append(top, fs)
		case fs.session.Harness == "claude-code" && fs.session.Parent != "": // counted by activeSubagents
		case fs.session.State == model.StateWorking && now.Sub(fs.grewAt) < subagentFor:
			children[parents[fs]]++
		}
	}
	out := make([]model.Session, 0, len(top))
	for _, fs := range top {
		s := fs.session
		s.Subagents = fs.subs + children[s.ID]
		h := helped[s.ID]
		s.InputTokens += h.Input
		s.OutputTokens += h.Output
		s.CacheTokens += h.Cached
		s.CostUSD += h.CostUSD
		if title := c.codexTitles[s.ID]; title != "" {
			s.Title, s.GoalDerived = title, false
		}
		p := c.running[s.ID]
		if len(s.Events) == 0 { // open, but nothing asked yet
			s.State, s.StateBasis, s.Activity = model.StateIdle, model.BasisExplicit, "Open, nothing asked yet"
			if s.Title == "" {
				s.Title = "New chat"
			}
			if s.Project == "" && p.CWD != "" {
				s.CWD = p.CWD
				s.Root = adapters.ProjectRoot(p.CWD)
				s.Project = filepath.Base(s.Root)
			}
			if s.LastEvent.IsZero() {
				s.Started, s.LastEvent = fs.grewAt, fs.grewAt
			}
		}
		if s.Title == "" {
			s.Title = "Goal unavailable"
		}
		before := s
		settle(&s, fs.grewAt, now)
		c.correct(&s, before)
		quietSince := fs.grewAt
		if since := time.UnixMilli(p.Since); since.After(quietSince) {
			quietSince = since // it may have just started, with nothing logged yet
		}
		s.Stuck = stuck(&s, quietSince, now)
		out = append(out, s)
	}
	return out
}

func (c *Collector) Snapshot() model.Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	sessions := c.sessions(now)

	for i := range sessions {
		sessions[i].Events, sessions[i].CWD = nil, "" // sent only by Session, on click
	}
	rank := func(s *model.Session) int {
		switch {
		case needsAttention(s, now):
			return 0
		case isActive(s):
			return 1
		case s.OpenNow:
			return 2
		}
		return 3
	}
	sort.Slice(sessions, func(i, j int) bool {
		a, b := &sessions[i], &sessions[j]
		if ra, rb := rank(a), rank(b); ra != rb {
			return ra < rb
		}
		// Active rows keep a fixed order so they do not swap places while you read.
		if rank(a) < 2 && !a.Started.Equal(b.Started) {
			return a.Started.After(b.Started)
		}
		if !a.LastEvent.Equal(b.LastEvent) {
			return a.LastEvent.After(b.LastEvent)
		}
		return a.ID < b.ID
	})

	return model.Snapshot{
		GeneratedAt: now, Loading: !c.loaded, Plan: c.plan,
		Sessions: sessions, Subscriptions: c.subscriptions(sessions, now),
	}
}

func (c *Collector) Models() []model.ModelInfo {
	return adapters.LoadModels(filepath.Join(c.home, ".commandcode"), c.plan)
}
