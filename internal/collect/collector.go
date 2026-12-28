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

	"agent-observatory/internal/adapters"
	"agent-observatory/internal/model"
)

const (
	pollInterval     = 2 * time.Second
	discoverInterval = 30 * time.Second
	maxAge           = 14 * 24 * time.Hour

	growingFor     = 15 * time.Second // written this recently counts as running
	subagentFor    = 60 * time.Second // subagent logs grow in bursts
	idleAfter      = 10 * time.Minute
	finishedAfter  = 30 * time.Minute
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
	size    int64                  // size when last read
	offset  int64                  // end of the last complete line
	grewAt  time.Time              // last write
	subs    int                    // Claude subagents writing now
	days    map[string]model.Usage // by local date
}

// Collector is filled by the single Run goroutine. mu guards everything below
// it, because HTTP handlers read while Run writes.
type Collector struct {
	home     string
	plan     string
	adapters []adapter

	// Notify, if set before Run, is called when a session starts needing you.
	Notify func(Alert)

	mu          sync.Mutex
	files       map[string]*fileState
	codexTitles map[string]string
	quotas      quotas
	version     uint64
	loaded      bool
	needing     map[string]string // sessions already alerted, by state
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
	c.mu.Unlock()

	c.refreshQuotas()

	cutoff := time.Now().Add(-maxAge)
	for _, a := range c.adapters {
		for _, p := range a.Files() {
			info, err := os.Stat(p)
			if err != nil || info.ModTime().Before(cutoff) {
				continue
			}
			c.mu.Lock()
			if c.files[p] == nil {
				fs := &fileState{adapter: a, path: p}
				fs.reset()
				c.files[p] = fs
				fs.read(info)
				c.version++
			}
			c.mu.Unlock()
		}
	}
}

func (c *Collector) poll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for path, fs := range c.files {
		info, err := os.Stat(path)
		if err != nil || now.Sub(info.ModTime()) > maxAge {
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
	fs.days = map[string]model.Usage{}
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
		fs.offset += int64(len(line))
		before := usageOf(&fs.session)
		fs.adapter.Parse(&fs.session, line)
		fs.addUsage(before)
	}
	if cc, ok := fs.adapter.(adapters.CommandCode); ok && (fs.session.Title == "" || fs.session.GoalDerived) {
		if title := cc.ReadTitle(fs.path); title != "" {
			fs.session.Title, fs.session.GoalDerived = title, false
		}
	}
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
	for _, s := range c.sessions(time.Now()) {
		if s.Harness == harness && s.ID == id {
			s.Events = append([]model.Event(nil), s.Events...)
			return s, true
		}
	}
	return model.Session{}, false
}

// sessions returns settled copies of the top-level sessions. Callers hold mu.
func (c *Collector) sessions(now time.Time) []model.Session {
	children := map[string]int{}
	var top []*fileState
	for _, fs := range c.files {
		switch {
		case len(fs.session.Events) == 0: // opened but never used
		case fs.session.Parent == "":
			top = append(top, fs)
		case fs.session.State == model.StateWorking && now.Sub(fs.grewAt) < subagentFor:
			children[fs.session.Parent]++
		}
	}
	out := make([]model.Session, 0, len(top))
	for _, fs := range top {
		s := fs.session
		s.Subagents = fs.subs + children[s.ID]
		if title := c.codexTitles[s.ID]; title != "" {
			s.Title, s.GoalDerived = title, false
		}
		if s.Title == "" {
			s.Title = "Goal unavailable"
		}
		settle(&s, fs.grewAt, now)
		out = append(out, s)
	}
	return out
}

func (c *Collector) Snapshot() model.Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	sessions := c.sessions(now)

	var counts model.Counts
	for i := range sessions {
		s := &sessions[i]
		s.Events, s.CWD = nil, "" // sent only by Session, on click
		switch {
		case isActive(s):
			counts.Active++
		case needsAttention(s, now):
			counts.Attention++
		case s.State == model.StateFinished && sameDay(s.LastEvent, now):
			counts.FinishedToday++
		}
	}
	rank := func(s *model.Session) int {
		switch {
		case needsAttention(s, now):
			return 0
		case isActive(s):
			return 1
		}
		return 2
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

	subs := c.subscriptions(sessions, now)
	for _, sub := range subs {
		risk := sub.State == "blocked"
		for _, w := range sub.Windows {
			risk = risk || w.UsedPercent != nil && *w.UsedPercent >= 80
		}
		if risk {
			counts.QuotaAtRisk++
		}
	}
	return model.Snapshot{
		GeneratedAt: now, Loading: !c.loaded, Plan: c.plan,
		Sessions: sessions, Subscriptions: subs, Counts: counts,
	}
}

func (c *Collector) Models() []model.ModelInfo {
	return adapters.LoadModels(filepath.Join(c.home, ".commandcode"), c.plan)
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Local().Date()
	by, bm, bd := b.Local().Date()
	return ay == by && am == bm && ad == bd
}
