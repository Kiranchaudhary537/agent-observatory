package server

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"time"

	"github.com/Kiranchaudhary537/agent-observatory/internal/collect"
	"github.com/Kiranchaudhary537/agent-observatory/internal/stop"
)

//go:embed all:web
var webFS embed.FS

type Server struct {
	col     *collect.Collector
	stopper *stop.Stopper
	mux     *http.ServeMux
}

func New(col *collect.Collector, stopper *stop.Stopper) (*Server, error) {
	assets, err := fs.Sub(webFS, "web")
	if err != nil {
		return nil, err
	}
	s := &Server{col: col, stopper: stopper, mux: http.NewServeMux()}
	s.mux.Handle("/", http.FileServer(http.FS(assets)))
	s.mux.HandleFunc("/api/snapshot", s.snapshot)
	s.mux.HandleFunc("/api/session", s.session)
	s.mux.HandleFunc("/api/usage", s.usage)
	s.mux.HandleFunc("GET /api/process", s.process)
	s.mux.HandleFunc("POST /api/stop", s.stop)
	s.mux.HandleFunc("GET /api/network", s.network)
	s.mux.HandleFunc("GET /api/timeline", s.timeline)
	s.mux.HandleFunc("GET /api/results", s.results)
	s.mux.HandleFunc("GET /api/live", s.live)
	s.mux.HandleFunc("POST /api/test-alert", s.testAlert)
	s.mux.HandleFunc("/api/models", s.models)
	s.mux.HandleFunc("/api/events", s.events)
	s.mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	return s, nil
}

// Handler rejects requests whose Host is not loopback, so a website cannot
// read session data by pointing its own domain at 127.0.0.1.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if !isLoopback(host) {
			http.Error(w, "loopback only", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Frame-Options", "DENY") // no other page can trick you into clicking Stop
		s.mux.ServeHTTP(w, r)
	})
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
}

func (s *Server) snapshot(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.col.Snapshot())
}

func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	found, ok := s.col.Session(q.Get("harness"), q.Get("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	noStore(w)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(found)
}

func (s *Server) process(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	p, err := s.stopper.Find(r.URL.Query().Get("id"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(p)
}

// stop accepts only the dashboard's own page: any website can post to
// 127.0.0.1, but the browser then sends that site's Origin.
func (s *Server) stop(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "http://"+r.Host {
		http.Error(w, "only the dashboard can stop a session", http.StatusForbidden)
		return
	}
	var p stop.Process
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&p); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	exited, err := s.stopper.Stop(p)
	switch {
	case errors.Is(err, stop.ErrNotRunning), errors.Is(err, stop.ErrChanged), errors.Is(err, stop.ErrBusy):
		http.Error(w, err.Error(), http.StatusConflict)
		return
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	noStore(w)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"exited": exited})
}

func (s *Server) usage(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.col.Usage())
}

func (s *Server) network(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.col.Network())
}

func (s *Server) timeline(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.col.Timeline())
}

func (s *Server) results(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.col.Results())
}

func (s *Server) live(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.col.Live())
}

func (s *Server) testAlert(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Header.Get("Origin") != "http://"+r.Host:
		http.Error(w, "only the dashboard can send a test", http.StatusForbidden)
	case s.col.Notify == nil:
		http.Error(w, "alerts are turned off", http.StatusConflict)
	default:
		s.col.Notify(collect.Alert{Title: "Agent Observatory", Body: "Alerts work. You will see one when an agent needs you."})
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.col.Models())
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	var sentVersion uint64
	var sentAt time.Time
	for {
		// Resend while nothing is written too: sessions go idle as time passes.
		if v := s.col.Version(); v != sentVersion || time.Since(sentAt) > 15*time.Second {
			data, err := json.Marshal(s.col.Snapshot())
			if err != nil {
				return
			}
			if _, err := fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", data); err != nil {
				return
			}
			flusher.Flush()
			sentVersion, sentAt = v, time.Now()
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}

func Listen(addr string) (net.Listener, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || !isLoopback(host) {
		return nil, fmt.Errorf("%s is not a loopback address", addr)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("%s is not available: %w", addr, err)
	}
	return ln, nil
}
