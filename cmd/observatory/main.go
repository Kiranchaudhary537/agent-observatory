package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/collect"
	"github.com/Kiranchaudhary537/agent-observatory/internal/reply"
	"github.com/Kiranchaudhary537/agent-observatory/internal/server"
	"github.com/Kiranchaudhary537/agent-observatory/internal/stop"
)

func main() {
	var (
		addr  = flag.String("addr", "127.0.0.1:47831", "loopback listen address")
		plan  = flag.String("plan", envOr("OBSERVATORY_PLAN", "goat"), "Command Code plan for model access")
		alert = flag.Bool("notify", true, "show a macOS notification when an agent needs you or fails")
		open  = flag.Bool("open", true, "open the dashboard in a browser")
	)
	flag.Parse()

	home, err := os.UserHomeDir()
	if err != nil {
		fatal(err)
	}
	home, _ = filepath.EvalSymlinks(home)

	col := collect.New(home, *plan)
	if *alert {
		col.Notify = notify
	}
	sender := reply.New(home)
	defer sender.Close()
	srv, err := server.New(col, stop.New(home), sender)
	if err != nil {
		fatal(err)
	}
	ln, err := server.Listen(*addr)
	if err != nil {
		fatal(err)
	}

	done := make(chan struct{})
	go col.Run(done)

	url := "http://" + *addr
	fmt.Printf("Agent Observatory\n  %s\n  loopback only · Ctrl+C to stop\n", url)
	if *open {
		go openBrowser(url)
	}

	httpSrv := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		close(done)
		_ = httpSrv.Close()
	}()
	if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
		fatal(err)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "observatory:", err)
	os.Exit(1)
}
