package server

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agent-observatory/internal/collect"
)

func TestLoopbackOnly(t *testing.T) {
	srv, err := New(collect.New(t.TempDir(), "goat"))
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
	srv, err := New(collect.New(t.TempDir(), "goat"))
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
