// Package stop asks one Claude Code process to quit. It never force-quits.
package stop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	ErrNotRunning = errors.New("this session is not running, or cannot be matched to one process")
	ErrChanged    = errors.New("this session's process changed, so nothing was stopped")
	ErrBusy       = errors.New("another stop is still in progress")
)

// apps lists where stopping has been tried on a real session. Others get no button.
var apps = map[string]string{
	"cli":            "Terminal",
	"claude-desktop": "Claude app",
}

// Process is what the user confirms, and what is checked again before the signal.
type Process struct {
	Session string `json:"session"`
	PID     int    `json:"pid"`
	Started string `json:"started"`
	App     string `json:"app"`
}

type Stopper struct {
	Dir  string        // Claude Code's record of running sessions
	Wait time.Duration // how long to wait for the process to exit
	mu   sync.Mutex
}

func New(home string) *Stopper {
	return &Stopper{Dir: filepath.Join(home, ".claude", "sessions"), Wait: 10 * time.Second}
}

// Find returns the live process of a session. Two processes on one session
// count as no match, because either could be the wrong one.
func (s *Stopper) Find(session string) (Process, error) {
	var found []Process
	paths, _ := filepath.Glob(filepath.Join(s.Dir, "*.json"))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var r struct {
			PID        int    `json:"pid"`
			SessionID  string `json:"sessionId"`
			ProcStart  string `json:"procStart"`
			Entrypoint string `json:"entrypoint"`
		}
		if json.Unmarshal(data, &r) != nil || session == "" || r.SessionID != session ||
			r.PID <= 1 || filepath.Base(path) != strconv.Itoa(r.PID)+".json" {
			continue
		}
		uid, started, program, err := inspect(r.PID)
		if err != nil || uid != os.Getuid() || program != "claude" || started != squash(r.ProcStart) {
			continue
		}
		found = append(found, Process{session, r.PID, started, apps[r.Entrypoint]})
	}
	if len(found) != 1 || found[0].App == "" {
		return Process{}, ErrNotRunning
	}
	return found[0], nil
}

// Stop signals the confirmed process if it is still the same one, and reports
// whether it exited in time.
func (s *Stopper) Stop(confirmed Process) (exited bool, err error) {
	if !s.mu.TryLock() {
		return false, ErrBusy
	}
	defer s.mu.Unlock()
	defer func() {
		fmt.Fprintf(os.Stderr, "%s stop session=%q pid=%d exited=%t err=%v\n",
			time.Now().Format(time.RFC3339), confirmed.Session, confirmed.PID, exited, err)
	}()

	now, err := s.Find(confirmed.Session)
	if err != nil {
		return false, err
	}
	if now != confirmed {
		return false, ErrChanged
	}
	if err := syscall.Kill(now.PID, syscall.SIGTERM); err != nil {
		return false, fmt.Errorf("could not stop the session: %w", err)
	}
	for deadline := time.Now().Add(s.Wait); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if gone(now) {
			return true, nil
		}
	}
	return gone(now), nil
}

func gone(p Process) bool {
	if errors.Is(syscall.Kill(p.PID, 0), syscall.ESRCH) {
		return true
	}
	_, started, _, err := inspect(p.PID)
	return err == nil && started != p.Started // the ID now belongs to another process
}

// inspect asks ps in UTC and the C locale, the form Claude Code records.
func inspect(pid int) (uid int, started, program string, err error) {
	cmd := exec.Command("/bin/ps", "-o", "uid=,lstart=,comm=", "-p", strconv.Itoa(pid))
	cmd.Env = []string{"TZ=UTC", "LC_ALL=C"}
	out, err := cmd.Output()
	if err != nil {
		return 0, "", "", err
	}
	f := strings.Fields(string(out)) // uid, five date fields, then a path that may hold spaces
	if len(f) < 7 {
		return 0, "", "", fmt.Errorf("unexpected ps output %q", out)
	}
	uid, err = strconv.Atoi(f[0])
	return uid, strings.Join(f[1:6], " "), filepath.Base(strings.Join(f[6:], " ")), err
}

func squash(s string) string { return strings.Join(strings.Fields(s), " ") }
