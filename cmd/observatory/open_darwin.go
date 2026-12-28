//go:build darwin

package main

import (
	"os/exec"
	"time"
)

func openBrowser(url string) {
	time.Sleep(400 * time.Millisecond)
	_ = exec.Command("open", url).Start()
}
