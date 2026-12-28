package stop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// The test binary doubles as the dummy process.
func TestMain(m *testing.M) {
	if mode := os.Getenv("STOP_DUMMY"); mode != "" {
		if mode == "stubborn" {
			signal.Ignore(syscall.SIGTERM)
		}
		fmt.Println("ready")
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func dummy(t *testing.T, name, mode string) int {
	t.Helper()
	self, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, self, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path)
	cmd.Env = append(os.Environ(), "STOP_DUMMY="+mode)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := out.Read(make([]byte, 8)); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
	return cmd.Process.Pid
}

func record(t *testing.T, s *Stopper, pid int, session, app, started string) {
	t.Helper()
	if started == "" {
		var err error
		if _, started, _, err = inspect(pid); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := json.Marshal(map[string]any{"pid": pid, "sessionId": session, "entrypoint": app, "procStart": started})
	if err := os.WriteFile(filepath.Join(s.Dir, fmt.Sprint(pid)+".json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func TestStopsOnlyTheConfirmedSession(t *testing.T) {
	s := &Stopper{Dir: t.TempDir(), Wait: 5 * time.Second}
	target, other := dummy(t, "claude", "normal"), dummy(t, "claude", "normal")
	record(t, s, target, "a", "cli", "")
	record(t, s, other, "b", "cli", "")
	p, err := s.Find("a")
	if err != nil || p.PID != target {
		t.Fatalf("got %+v, %v", p, err)
	}
	if exited, err := s.Stop(p); !exited || err != nil {
		t.Errorf("exited %t, %v", exited, err)
	}
	if alive(target) || !alive(other) {
		t.Errorf("target alive %t, other alive %t", alive(target), alive(other))
	}
}

func TestRefusesAnUnsureMatch(t *testing.T) {
	const old = "Mon Jan 1 00:00:00 2024"
	for name, c := range map[string]struct{ program, app, started string }{
		"reused process ID": {"claude", "cli", old},
		"another program":   {"editor", "cli", ""},
		"untested app":      {"claude", "somewhere-new", ""},
	} {
		s := &Stopper{Dir: t.TempDir()}
		pid := dummy(t, c.program, "normal")
		record(t, s, pid, "a", c.app, c.started)
		_, started, _, _ := inspect(pid)
		if _, err := s.Stop(Process{"a", pid, started, "Terminal"}); !errors.Is(err, ErrNotRunning) {
			t.Errorf("%s: %v", name, err)
		}
		if !alive(pid) {
			t.Errorf("%s: process was stopped", name)
		}
	}

	s := &Stopper{Dir: t.TempDir()}
	one, two := dummy(t, "claude", "normal"), dummy(t, "claude", "normal")
	record(t, s, one, "a", "cli", "")
	p, err := s.Find("a")
	if err != nil {
		t.Fatal(err)
	}
	stale := p
	stale.PID = two
	if _, err := s.Stop(stale); !errors.Is(err, ErrChanged) {
		t.Errorf("changed process: %v", err)
	}
	record(t, s, two, "a", "cli", "")
	if _, err := s.Stop(p); !errors.Is(err, ErrNotRunning) {
		t.Errorf("two processes: %v", err)
	}
	if !alive(one) || !alive(two) {
		t.Error("an unsure match was stopped")
	}
}

func TestNeverForces(t *testing.T) {
	s := &Stopper{Dir: t.TempDir(), Wait: 500 * time.Millisecond}
	pid := dummy(t, "claude", "stubborn")
	record(t, s, pid, "a", "cli", "")
	p, err := s.Find("a")
	if err != nil {
		t.Fatal(err)
	}
	if exited, err := s.Stop(p); exited || err != nil {
		t.Errorf("exited %t, %v", exited, err)
	}
	if !alive(pid) {
		t.Error("process was forced to quit")
	}
}
