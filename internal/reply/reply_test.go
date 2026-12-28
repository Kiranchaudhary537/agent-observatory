package reply

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const id = "0b7f3a52-1111-4222-8333-123456789abc"

// fake stands in for claude: it notes how it was called, then does what script says.
func fake(t *testing.T, script string) (*Sender, string) {
	t.Helper()
	dir := t.TempDir()
	program := filepath.Join(dir, "claude")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > args\ncat > input\npwd > where\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Sender{Program: program, jobs: map[string]*job{}}, dir
}

func wait(t *testing.T, s *Sender, session, want string) State {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if st, _ := s.State(session); st.State == want {
			return st
		}
	}
	st, _ := s.State(session)
	t.Fatalf("state is %+v, want %s", st, want)
	return st
}

func TestMessageIsInputNotArguments(t *testing.T) {
	s, dir := fake(t, "echo fine")
	text := "$(touch hacked); `id` --dangerously-skip-permissions\n\"quoted\""
	if err := s.Send(id, dir, text); err != nil {
		t.Fatal(err)
	}
	wait(t, s, id, "done")
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	if got := strings.Fields(string(args)); strings.Join(got, " ") != "--print --permission-mode default --resume "+id {
		t.Errorf("arguments: %q", got)
	}
	if input, _ := os.ReadFile(filepath.Join(dir, "input")); string(input) != text {
		t.Errorf("input: %q", input)
	}
	if _, err := os.Stat(filepath.Join(dir, "hacked")); err == nil {
		t.Error("the message was run by a shell")
	}
}

func TestLimits(t *testing.T) {
	s, dir := fake(t, "exec sleep 30")
	defer s.Close()
	for text, want := range map[string]error{" \n": ErrEmpty, strings.Repeat("é", maxText+1): ErrLong} {
		if err := s.Send(id, dir, text); !errors.Is(err, want) {
			t.Errorf("got %v, want %v", err, want)
		}
	}
	if err := s.Send("--continue", dir, "hi"); !errors.Is(err, ErrID) {
		t.Errorf("an option passed as an ID: %v", err)
	}
	if err := s.Send(id, dir, "hi"); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(id, dir, "again"); !errors.Is(err, ErrBusy) {
		t.Errorf("second reply: %v", err)
	}
	if err := s.Send(strings.Replace(id, "0", "1", 1), dir, "hi"); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(strings.Replace(id, "0", "2", 1), dir, "hi"); !errors.Is(err, ErrTooMany) {
		t.Errorf("third at once: %v", err)
	}
	if !s.Stop(id) || s.Stop("unknown") {
		t.Error("stop")
	}
	wait(t, s, id, "stopped")
}

func TestFailureSaysWhy(t *testing.T) {
	s, dir := fake(t, "echo 'No conversation found' >&2; exit 1")
	if err := s.Send(id, dir, "hi"); err != nil {
		t.Fatal(err)
	}
	if st := wait(t, s, id, "failed"); st.Note != "No conversation found" {
		t.Errorf("note: %q", st.Note)
	}
}
