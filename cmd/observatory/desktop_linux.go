package main

import (
	"fmt"
	"os"
	"os/exec"

	"github.com/Kiranchaudhary537/agent-observatory/internal/collect"
)

func openBrowser(url string) { _ = exec.Command("xdg-open", url).Run() }

func notify(a collect.Alert) {
	if err := exec.Command("notify-send", "--", a.Title, a.Body).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "observatory: notification failed:", err)
	}
}
