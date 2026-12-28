// Package reply sends one message of yours to a closed Claude Code session.
// It runs Claude Code itself, which asks for no permission it would not have
// had anyway: what your own settings do not already allow is refused.
package reply

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	maxText = 8000
	atOnce  = 2
	limit   = 30 * time.Minute
)

var (
	ErrEmpty   = errors.New("write a message first")
	ErrLong    = fmt.Errorf("the message is longer than %d characters", maxText)
	ErrBusy    = errors.New("a reply to this session is still being worked on")
	ErrTooMany = fmt.Errorf("%d replies are already being worked on", atOnce)
	ErrID      = errors.New("this is not a session ID")
	ErrNoTool  = errors.New("the claude command was not found")
)

var isID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// State is how the latest reply to a session is going.
type State struct {
	State string    `json:"state"` // running | done | failed | stopped
	Note  string    `json:"note,omitempty"`
	At    time.Time `json:"at"`
}

type job struct {
	State
	cancel context.CancelFunc
}

type Sender struct {
	Program string // path of claude
	mu      sync.Mutex
	jobs    map[string]*job
}

// New looks for claude where it is usually installed, because a background
// service does not have your terminal's PATH.
func New(home string) *Sender {
	s := &Sender{jobs: map[string]*job{}}
	if p, err := exec.LookPath("claude"); err == nil {
		s.Program = p
		return s
	}
	for _, p := range []string{filepath.Join(home, ".local/bin/claude"), "/opt/homebrew/bin/claude", "/usr/local/bin/claude"} {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			s.Program = p
			break
		}
	}
	return s
}

// Send starts Claude Code on the session and returns at once.
func (s *Sender) Send(session, dir, text string) error {
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return ErrEmpty
	case len([]rune(text)) > maxText:
		return ErrLong
	case !isID.MatchString(session):
		return ErrID
	case s.Program == "":
		return ErrNoTool
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	running := 0
	for _, j := range s.jobs {
		if j.State.State == "running" {
			running++
		}
	}
	if j := s.jobs[session]; j != nil && j.State.State == "running" {
		return ErrBusy
	}
	if running >= atOnce {
		return ErrTooMany
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	// The text goes in as input, never as an argument or through a shell.
	cmd := exec.CommandContext(ctx, s.Program, "--print", "--permission-mode", "default", "--resume", session)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(text)
	cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(s.Program)+":/opt/homebrew/bin:/usr/local/bin:"+os.Getenv("PATH"))
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	if err := cmd.Start(); err != nil {
		cancel()
		return fmt.Errorf("could not start claude: %w", err)
	}
	fmt.Fprintf(os.Stderr, "%s reply session=%q pid=%d\n", time.Now().Format(time.RFC3339), session, cmd.Process.Pid)
	j := &job{State{State: "running", At: time.Now()}, cancel}
	s.jobs[session] = j
	go func() {
		err := cmd.Wait()
		s.mu.Lock()
		defer s.mu.Unlock()
		j.At = time.Now()
		switch {
		case ctx.Err() == context.DeadlineExceeded:
			j.State.State, j.Note = "stopped", "It was stopped after 30 minutes."
		case ctx.Err() != nil:
			j.State.State, j.Note = "stopped", "You stopped it."
		case err != nil:
			j.State.State, j.Note = "failed", lastLine(problem.String()+"\n"+out.String(), err.Error())
		default:
			j.State.State = "done"
		}
		cancel()
		fmt.Fprintf(os.Stderr, "%s reply session=%q %s\n", time.Now().Format(time.RFC3339), session, j.State.State)
	}()
	return nil
}

func lastLine(text, fallback string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	line := strings.TrimSpace(lines[len(lines)-1])
	if line == "" {
		return fallback
	}
	r := []rune(line)
	return string(r[:min(len(r), 300)])
}

func (s *Sender) State(session string) (State, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[session]
	if j == nil {
		return State{}, false
	}
	return j.State, true
}

// Stop ends the reply this dashboard started, and nothing else.
func (s *Sender) Stop(session string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[session]
	if j == nil || j.State.State != "running" {
		return false
	}
	j.cancel()
	return true
}

// Close ends every reply still running, when the dashboard quits.
func (s *Sender) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		j.cancel()
	}
}
