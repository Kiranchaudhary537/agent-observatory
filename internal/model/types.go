package model

import "time"

const (
	StateRunning  = "running"
	StateWorking  = "working"
	StateWaiting  = "waiting"
	StateIdle     = "idle"
	StateFinished = "finished"
	StateFailed   = "failed"
	StateUnknown  = "unknown"

	BasisObserved = "observed"
	BasisInferred = "inferred"
	BasisExplicit = "explicit"
)

const maxEvents = 200

type Event struct {
	Time  time.Time `json:"time"`
	Kind  string    `json:"kind"`
	Label string    `json:"label"`
}

type Session struct {
	ID           string    `json:"id"`
	Harness      string    `json:"harness"`
	Title        string    `json:"title"`
	GoalDerived  bool      `json:"goalDerived"`
	Project      string    `json:"project"`
	CWD          string    `json:"cwd,omitempty"`
	GitBranch    string    `json:"gitBranch,omitempty"`
	Model        string    `json:"model,omitempty"`
	State        string    `json:"state"`
	StateBasis   string    `json:"stateBasis"`
	Activity     string    `json:"activity,omitempty"`
	Started      time.Time `json:"started"`
	LastEvent    time.Time `json:"lastEvent"`
	InputTokens  int64     `json:"inputTokens,omitempty"`
	OutputTokens int64     `json:"outputTokens,omitempty"`
	CacheTokens  int64     `json:"cacheTokens,omitempty"`
	CostUSD      float64   `json:"costUsd,omitempty"`
	Turns        int       `json:"turns,omitempty"`
	Subagents    int       `json:"subagents,omitempty"`
	Of           string    `json:"of,omitempty"`   // for a subagent: its session, as harness:id
	Kind         string    `json:"kind,omitempty"` // for a subagent
	Stuck        *Stuck    `json:"stuck,omitempty"`
	OpenNow      bool      `json:"openNow,omitempty"` // Claude Code only: its window or terminal is open
	Events       []Event   `json:"events,omitempty"`
	Open         *Open     `json:"open,omitempty"` // sent only for one session

	// Parser bookkeeping, never sent to the browser.
	Parent        string          `json:"-"`
	Entrypoint    string          `json:"-"`
	ForkedFrom    string          `json:"-"`
	ClaudeProject *ClaudeProject  `json:"claudeProject,omitempty"`
	Peers         []Peer          `json:"-"` // messages other sessions sent to this one
	Errors        Errors          `json:"-"`
	Pending       []Call          `json:"-"` // tools that have not answered yet
	GitRuns       []GitRun        `json:"-"`
	PRs           []string        `json:"-"`
	Edited        map[string]bool `json:"-"` // full paths
	Visited       map[string]bool `json:"-"` // folders it was in
	Root          string          `json:"-"` // folder of its project
	InRepo        bool            `json:"-"` // Root is a Git repository
	Folder        string          `json:"-"` // where Claude Code can resume it
	Asked         bool            `json:"-"` // its last reply ends with a question
	UsageID       string          `json:"-"`
	UsageCounts   [3]int64        `json:"-"`
	UsageWeight   float64         `json:"-"`
	NoCreditsAt   time.Time       `json:"-"`
	RepliedAt     time.Time       `json:"-"`
	Weight        float64         `json:"-"` // of its tokens, by what each kind costs
	Prompt        string          `json:"-"` // your latest message, shortened
	MidTurn       int             `json:"-"` // of Turns, those sent while it was working
	Steps         int             `json:"-"` // tools used
	Queued        int             `json:"-"` // messages waiting for it to finish
	Risks         []Risk          `json:"-"`
	Background    []Background    `json:"-"`
}

// Message is one entry of a conversation.
type Message struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"` // prompt | auto | system | reply | thinking | tool | result | note
	From string    `json:"from,omitempty"`
	Text string    `json:"text"`
	What string    `json:"what,omitempty"` // for a tool: the agent's own words, or the file
	Call string    `json:"call,omitempty"` // joins a tool to its result
	Bad  bool      `json:"bad,omitempty"`
	Cut  int       `json:"cut,omitempty"` // characters left out
}

// Page is a stretch of a conversation. From and To are places in its log.
type Page struct {
	Messages []Message `json:"messages"`
	From     int64     `json:"from"`
	To       int64     `json:"to"`
	End      bool      `json:"end"` // nothing comes after To yet
}

// Prompt is one message of yours and what the work after it used.
type Prompt struct {
	Session string    `json:"session"` // harness:id
	At      time.Time `json:"at"`
	Text    string    `json:"text"`
	Offset  int64     `json:"offset"` // in the session's log
	Steps   int       `json:"steps"`
	Agents  int       `json:"agents"` // subagents started
	Usage
}

// Risk is an action that could destroy something or reach outside its project.
type Risk struct {
	Session  string    `json:"session"`
	Subagent string    `json:"subagent,omitempty"`
	Call     string    `json:"-"`
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	Severe   bool      `json:"severe"`
	Command  string    `json:"command"`
	Result   string    `json:"result"` // done | failed | "" while unknown
}

// Background is a command a session left running while it went on.
type Background struct {
	ID      string    `json:"id"`
	Session string    `json:"session"`
	What    string    `json:"what,omitempty"`
	Command string    `json:"command"`
	At      time.Time `json:"at"`
	Left    time.Time `json:"-"` // when the session went on without it
	Ended   bool      `json:"-"`
}

// Leftover is a program working in a project that no app or terminal owns, or that serves a port.
type Leftover struct {
	PID     int    `json:"pid"`
	Command string `json:"command"`
	Project string `json:"project"`
	Folder  string `json:"folder"`
	Ports   []int  `json:"ports"`
	Orphan  bool   `json:"orphan"`
	Program
}

type Worktree struct {
	Repo   string `json:"repo"`
	Path   string `json:"path"`
	Branch string `json:"branch,omitempty"`
	Gone   bool   `json:"gone"` // its folder no longer exists
}

type Queue struct {
	Session string `json:"session"`
	Count   int    `json:"count"`
}

// Hidden is work that no window shows.
type Hidden struct {
	Background []Background `json:"background"`
	NoEnd      int          `json:"noEnd"` // commands whose end was never logged, and that are not running
	Queued     []Queue      `json:"queued"`
	Programs   []Leftover   `json:"programs"`
	Worktrees  []Worktree   `json:"worktrees"`
}

// Match is a message that holds the searched words.
type Match struct {
	Session  string    `json:"session"`
	Subagent string    `json:"subagent,omitempty"`
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	Text     string    `json:"text"`
	Offset   int64     `json:"offset"`
}

func (s *Session) Push(t time.Time, kind, label string) {
	s.Events = append(s.Events, Event{t, kind, label})
	if len(s.Events) > maxEvents {
		s.Events = s.Events[len(s.Events)-maxEvents:]
	}
}

func (s *Session) Set(state, basis, activity string) {
	s.State, s.StateBasis, s.Activity = state, basis, activity
}

func (s *Session) SetModel(t time.Time, m string) {
	if s.Model != "" && s.Model != m {
		s.Push(t, "model", "Model: "+m)
	}
	s.Model = m
}

// Call is one use of a tool.
type Call struct {
	ID      string    `json:"-"`
	Tool    string    `json:"tool"`
	What    string    `json:"what,omitempty"`    // the agent's own words, or the file
	Command string    `json:"command,omitempty"` // for a shell
	At      time.Time `json:"at"`
	Agent   string    `json:"agent,omitempty"` // the subagent using it
}

// GitRun is a command that may have made commits. Git itself says which.
type GitRun struct {
	Text     string
	From, To time.Time
}

type Commit struct {
	Hash  string       `json:"hash"`
	By    string       `json:"by,omitempty"` // the subagent that made it
	Title string       `json:"title"`
	Repo  string       `json:"repo"`
	At    time.Time    `json:"at"`
	Files []FileChange `json:"files"`
}

type FileChange struct {
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

// Result is what a session and its subagents left behind.
type Result struct {
	Commits []Commit `json:"commits"`
	PRs     []string `json:"prs"`
	Edited  []string `json:"edited"` // changed in a repository, but in none of Commits
	Files   int      `json:"files"`  // in Commits
	Added   int      `json:"added"`
	Removed int      `json:"removed"`
}

// Live is what an open session is doing and using this moment.
type Live struct {
	Calls  []Call    `json:"calls"`
	Open   bool      `json:"open"`   // its process is known, so the rest is too
	CPU    float64   `json:"cpu"`    // percent of one core
	Memory int64     `json:"memory"` // bytes
	Procs  []Program `json:"procs"`
}

type Program struct {
	Name   string  `json:"name"`
	CPU    float64 `json:"cpu"`
	Memory int64   `json:"memory"`
	For    string  `json:"for"` // as ps writes it: [[days-]hours:]minutes:seconds
}

// Stuck says why a working session may need a look. It is a hint, not a fact.
type Stuck struct {
	Kind  string `json:"kind"` // quiet | repeat
	Count int    `json:"count,omitempty"`
}

// Errors counts tool errors that keep coming back since your last message.
type Errors struct {
	Times map[string]int // by text, without its numbers
	Count int            // of the latest one
	At    time.Time
}

// Span is one stretch of a session's time: working, waiting (for your answer),
// or quiet (mid-task, but nothing was logged for long).
type Span struct {
	Kind string `json:"kind"`
	From int64  `json:"from"` // Unix seconds
	To   int64  `json:"to"`
}

// Track is the time of one session, or of one of its subagents.
type Track struct {
	Session  string `json:"session"` // harness:id
	Subagent string `json:"subagent,omitempty"`
	Spans    []Span `json:"spans"`
}

type Peer struct {
	From, Name string // the sender's ID in its own app, and its title then
	At         time.Time
}

// Open says how to get back to a session. App is where URL leads.
type Open struct {
	App     string `json:"app,omitempty"`
	URL     string `json:"url,omitempty"`
	Command string `json:"command,omitempty"` // resumes it in a terminal
	Note    string `json:"note,omitempty"`
}

// Subagent is work a session handed to another agent.
type Subagent struct {
	ID        string    `json:"id"`
	Session   string    `json:"session"` // harness:id
	Task      string    `json:"task"`
	Type      string    `json:"type,omitempty"`
	Model     string    `json:"model,omitempty"`
	State     string    `json:"state"`
	Started   time.Time `json:"started"`
	LastEvent time.Time `json:"lastEvent"`
	Output    int64     `json:"output"`
}

// Project is one folder that agents worked in, with its worktrees.
type Project struct {
	Name   string   `json:"name"`
	Paths  []string `json:"paths"` // more than one when folders share a name
	Repo   bool     `json:"repo"`
	Gone   bool     `json:"gone,omitempty"`
	Parts  []Part   `json:"parts"`
	Visits []Visit  `json:"visits"` // by sessions of other projects
	Known  []Known  `json:"known,omitempty"`
}

// Known says that a tool lists a folder as a project, and by which other name.
type Known struct {
	Tool string `json:"tool"`
	Name string `json:"name,omitempty"`
}

// ProjectList is every project: folders, and projects in the Claude app.
type ProjectList struct {
	Folders []Project    `json:"folders"`
	Claude  []AppProject `json:"claude"`
}

// AppProject is a project opened in the Claude app, where most of its work runs in the cloud.
type AppProject struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	Opened  time.Time   `json:"opened"`
	Threads []AppThread `json:"threads"`
}

type AppThread struct {
	ID     string    `json:"id"`
	Title  string    `json:"title"`
	Opened time.Time `json:"opened"`
}

// Part is a package inside a project, or one of its folders if it has no packages.
type Part struct {
	Path    string  `json:"path"` // "" is the rest of the project
	Package bool    `json:"package,omitempty"`
	Visits  []Visit `json:"visits"`
}

// Visit is one agent's work in a place. No files means it only went there.
type Visit struct {
	Session  string `json:"session"` // harness:id
	Subagent string `json:"subagent,omitempty"`
	Files    int    `json:"files"`
}

// Link connects two listed sessions, each as harness:id.
type Link struct {
	From  string    `json:"from"`
	To    string    `json:"to"`
	Kind  string    `json:"kind"` // fork | started | message
	Count int       `json:"count"`
	Last  time.Time `json:"last"`
}

type Network struct {
	Subagents []Subagent `json:"subagents"`
	Links     []Link     `json:"links"`
}

type QuotaWindow struct {
	Name string `json:"name"`
	// nil when the window has reset since the last reading.
	UsedPercent *float64   `json:"usedPercent,omitempty"`
	ResetsAt    *time.Time `json:"resetsAt,omitempty"`

	Length     time.Duration `json:"-"`
	StartsAt   *time.Time    `json:"startsAt,omitempty"`
	RunsOutAt  *time.Time    `json:"runsOutAt,omitempty"`  // at the average pace so far, if before the reset
	EndPercent *float64      `json:"endPercent,omitempty"` // otherwise, what will be used by the reset
}

type Subscription struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Plan    string        `json:"plan,omitempty"`
	State   string        `json:"state"` // ok | blocked | missing
	Detail  string        `json:"detail,omitempty"`
	Active  int           `json:"active"`
	Models  []string      `json:"models,omitempty"`
	Windows []QuotaWindow `json:"windows,omitempty"`
	ReadAt  *time.Time    `json:"readAt,omitempty"`
}

type ModelInfo struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Group      string `json:"group"`
	Context    int64  `json:"context,omitempty"`
	MinPlan    string `json:"minPlan,omitempty"`
	Accessible bool   `json:"accessible"`
	Free       bool   `json:"free"`
	OpenWeight bool   `json:"openWeight"`
	Starred    bool   `json:"starred"`
	// nil when the catalog lists no price.
	InputCost  *float64 `json:"inputCost,omitempty"`
	OutputCost *float64 `json:"outputCost,omitempty"`
}

type Snapshot struct {
	GeneratedAt   time.Time      `json:"generatedAt"`
	Loading       bool           `json:"loading"`
	Plan          string         `json:"plan"`
	Sessions      []Session      `json:"sessions"`
	Subscriptions []Subscription `json:"subscriptions"`
}

type Usage struct {
	Input   int64   `json:"input"` // includes cached
	Output  int64   `json:"output"`
	Cached  int64   `json:"cached"`
	CostUSD float64 `json:"costUsd"`
	Turns   int     `json:"turns"`
	Weight  float64 `json:"-"`
}

// Add adds o to u, or subtracts it when sign is -1.
func (u *Usage) Add(o Usage, sign int64) {
	u.Input += sign * o.Input
	u.Output += sign * o.Output
	u.Cached += sign * o.Cached
	u.CostUSD += float64(sign) * o.CostUSD
	u.Turns += int(sign) * o.Turns
	u.Weight += float64(sign) * o.Weight
}

// HourUsage is what one session used in one local hour with one model.
type HourUsage struct {
	Session string `json:"session"` // harness:id
	Hour    string `json:"hour"`    // 2006-01-02T15
	Model   string `json:"model,omitempty"`
	Usage
}

// ClaudeProject is the project in the Claude app that started a session.
type ClaudeProject struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Thread string `json:"thread,omitempty"`
}
