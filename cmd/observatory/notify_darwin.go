//go:build darwin

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/collect"
)

// notify passes the text as arguments, never as script, because goals can
// contain quotes or AppleScript.
func notify(a collect.Alert) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript",
		"-e", "on run argv",
		"-e", `display notification (item 2 of argv) with title (item 1 of argv) sound name "Glass"`,
		"-e", "end run", a.Title, a.Body).CombinedOutput()
	if err != nil {
		fmt.Fprintf(os.Stderr, "observatory: notification failed: %v %s\n", err, out)
	}
}
