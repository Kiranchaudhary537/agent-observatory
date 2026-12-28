package collect

import (
	"testing"
	"time"
)

func TestElapsed(t *testing.T) {
	for text, want := range map[string]time.Duration{
		"00:07": 7 * time.Second, "02:03:04": 2*time.Hour + 3*time.Minute + 4*time.Second,
		"26-11:59:45": 26*24*time.Hour + 11*time.Hour + 59*time.Minute + 45*time.Second,
	} {
		if got := elapsed(text); got != want {
			t.Errorf("%s: %v, want %v", text, got, want)
		}
	}
}

func TestBackgroundNeedsItsOwnProgram(t *testing.T) {
	tree := parsePS("10 1 100 0.0 10:00 claude\n11 10 100 0.0 09:58 server\n12 10 100 0.0 01:00 zsh\n13 12 100 0.0 01:00 sleep\n14 1 100 0.0 03:00 other")
	near := func(d time.Duration) bool { return tree.startedBetween(10, d-startSlack, d+startSlack) }
	if !near(time.Minute) {
		t.Error("the running command was not found")
	}
	if near(3 * time.Minute) {
		t.Error("matched a program the session did not start")
	}
}
