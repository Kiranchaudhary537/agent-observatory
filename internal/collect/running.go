package collect

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"syscall"

	"github.com/Kiranchaudhary537/agent-observatory/internal/model"
)

type process struct {
	PID        int    `json:"pid"`
	SessionID  string `json:"sessionId"`
	Status     string `json:"status"` // busy | idle | waiting
	WaitingFor string `json:"waitingFor"`
}

// Claude Code keeps a record while these run. Headless runs may have none.
var recorded = map[string]bool{"cli": true, "claude-vscode": true, "claude-desktop": true}

// readRunning returns the live Claude Code processes by session, or nil if
// this version of Claude Code keeps no record.
func readRunning(dir string) map[string]process {
	if _, err := os.Stat(dir); err != nil {
		return nil
	}
	running := map[string]process{}
	paths, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		var p process
		if err != nil || json.Unmarshal(data, &p) != nil || p.PID <= 1 || errors.Is(syscall.Kill(p.PID, 0), syscall.ESRCH) {
			continue // a crash leaves its record behind
		}
		running[p.SessionID] = p
	}
	return running
}

// refreshRunning is called with mu held.
func (c *Collector) refreshRunning() {
	now := readRunning(filepath.Join(c.home, ".claude", "sessions"))
	if !maps.Equal(now, c.running) {
		c.version++
	}
	c.running = now // always: empty means none are open, nil means no record is kept
}

// correct replaces what the log suggests with what the process says. before is
// the session as the log left it, not yet aged by settle.
func (c *Collector) correct(s *model.Session, before model.Session) {
	if s.Harness != "claude-code" || c.running == nil {
		return
	}
	p, open := c.running[s.ID]
	unfinished := before.State == model.StateWorking || before.State == model.StateWaiting
	switch {
	case p.Status == "waiting":
		if s.State != model.StateWaiting {
			s.Set(model.StateWaiting, model.BasisExplicit, "Waiting for your answer: "+p.WaitingFor)
		}
	case p.Status == "busy" && before.State == model.StateWorking && s.State == model.StateIdle:
		s.Set(model.StateWorking, model.BasisExplicit, before.Activity)
	case !open && unfinished && recorded[s.Entrypoint]:
		s.Subagents = 0
		s.Set(model.StateIdle, model.BasisInferred, "Session closed before it finished")
	}
}
