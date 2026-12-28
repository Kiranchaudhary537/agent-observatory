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
	Events       []Event   `json:"events,omitempty"`

	// Parser bookkeeping, never sent to the browser.
	Parent      string    `json:"-"`
	UsageID     string    `json:"-"`
	UsageCounts [3]int64  `json:"-"`
	NoCreditsAt time.Time `json:"-"`
	RepliedAt   time.Time `json:"-"`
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

type QuotaWindow struct {
	Name string `json:"name"`
	// nil when the window has reset since the last reading.
	UsedPercent *float64   `json:"usedPercent,omitempty"`
	ResetsAt    *time.Time `json:"resetsAt,omitempty"`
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

type Counts struct {
	Active        int `json:"active"`
	Attention     int `json:"attention"`
	FinishedToday int `json:"finishedToday"`
	QuotaAtRisk   int `json:"quotaAtRisk"`
}

type Snapshot struct {
	GeneratedAt   time.Time      `json:"generatedAt"`
	Loading       bool           `json:"loading"`
	Plan          string         `json:"plan"`
	Sessions      []Session      `json:"sessions"`
	Subscriptions []Subscription `json:"subscriptions"`
	Counts        Counts         `json:"counts"`
}

type Usage struct {
	Input   int64   `json:"input"` // includes cached
	Output  int64   `json:"output"`
	Cached  int64   `json:"cached"`
	CostUSD float64 `json:"costUsd"`
	Turns   int     `json:"turns"`
}

// Add adds o to u, or subtracts it when sign is -1.
func (u *Usage) Add(o Usage, sign int64) {
	u.Input += sign * o.Input
	u.Output += sign * o.Output
	u.Cached += sign * o.Cached
	u.CostUSD += float64(sign) * o.CostUSD
	u.Turns += int(sign) * o.Turns
}

type DaySession struct {
	ID      string `json:"id"`
	Harness string `json:"harness"`
	Title   string `json:"title"`
	State   string `json:"state"` // now, not at the end of that day
	Usage   Usage  `json:"usage"`
}

type ProjectDay struct {
	Name        string       `json:"name"`
	Usage       Usage        `json:"usage"`
	CostMissing int          `json:"costMissing"`
	Sessions    []DaySession `json:"sessions"`
}

type Day struct {
	Date        string       `json:"date"`
	Sessions    int          `json:"sessions"`
	Finished    int          `json:"finished"`
	Usage       Usage        `json:"usage"`
	CostMissing int          `json:"costMissing"` // logs with usage but no cost
	Projects    []ProjectDay `json:"projects"`
}
