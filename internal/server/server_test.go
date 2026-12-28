package server

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Kiranchaudhary537/agent-observatory/internal/collect"
	"github.com/Kiranchaudhary537/agent-observatory/internal/reply"
	"github.com/Kiranchaudhary537/agent-observatory/internal/stop"
)

func TestLoopbackOnly(t *testing.T) {
	srv, err := New(collect.New(t.TempDir(), "goat"), stop.New(t.TempDir()), &reply.Sender{})
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]int{
		"127.0.0.1:47831": 200, "localhost:47831": 200, "[::1]:47831": 200,
		"evil.example:47831": 403, "192.168.1.5:47831": 403,
	} {
		r := httptest.NewRequest("GET", "/api/snapshot", nil)
		r.Host = host
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s: got %d, want %d", host, w.Code, want)
		}
	}
	if ln, err := Listen("0.0.0.0:0"); err == nil {
		ln.Close()
		t.Error("listened on a public address")
	}
}

func TestEveryTabGetsASnapshot(t *testing.T) {
	srv, err := New(collect.New(t.TempDir(), "goat"), stop.New(t.TempDir()), &reply.Sender{})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	for i := 0; i < 2; i++ {
		res, err := http.Get(ts.URL + "/api/events")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		line, err := bufio.NewReader(res.Body).ReadString('\n')
		if err != nil || !strings.HasPrefix(line, "event: snapshot") {
			t.Errorf("tab %d: %q %v", i, line, err)
		}
	}
}

func TestOnlyTheDashboardCanStop(t *testing.T) {
	srv, err := New(collect.New(t.TempDir(), "goat"), stop.New(t.TempDir()), &reply.Sender{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		method, origin string
		want           int
	}{
		{"POST", "http://127.0.0.1:47831", 409}, // allowed through, but no such session
		{"POST", "https://evil.example", 403},
		{"POST", "http://127.0.0.1:3000", 403},
		{"POST", "null", 403},
		{"POST", "", 403},
		{"GET", "http://127.0.0.1:47831", 404},
	} {
		r := httptest.NewRequest(c.method, "/api/stop", strings.NewReader(`{"session":"a","pid":1}`))
		r.Host = "127.0.0.1:47831"
		r.Header.Set("Origin", c.origin)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s from %q: got %d, want %d", c.method, c.origin, w.Code, c.want)
		}
	}
}

func TestOnlyTheDashboardCanReply(t *testing.T) {
	srv, err := New(collect.New(t.TempDir(), "goat"), stop.New(t.TempDir()), &reply.Sender{})
	if err != nil {
		t.Fatal(err)
	}
	for origin, want := range map[string]int{"": 403, "http://evil.example": 403, "null": 403, "http://127.0.0.1:47831": 409} {
		for _, path := range []string{"/api/reply", "/api/reply/stop?id=x"} {
			r := httptest.NewRequest("POST", path, strings.NewReader(`{"harness":"claude-code","id":"x","text":"hi"}`))
			r.Host = "127.0.0.1:47831"
			r.Header.Set("Origin", origin)
			w := httptest.NewRecorder()
			srv.Handler().ServeHTTP(w, r)
			if w.Code != want {
				t.Errorf("%s from %q: got %d, want %d", path, origin, w.Code, want)
			}
		}
	}
}
