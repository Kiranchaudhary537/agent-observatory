package server

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"time"

	"agent-observatory/internal/collect"
)

//go:embed all:web
var webFS embed.FS

type Server struct {
	col *collect.Collector
	mux *http.ServeMux
}

func New(col *collect.Collector) (*Server, error) {
	assets, err := fs.Sub(webFS, "web")
	if err != nil {
		return nil, err
	}
	s := &Server{col: col, mux: http.NewServeMux()}
	s.mux.Handle("/", http.FileServer(http.FS(assets)))
	s.mux.HandleFunc("/api/snapshot", s.snapshot)
	s.mux.HandleFunc("/api/session", s.session)
	s.mux.HandleFunc("/api/day", s.day)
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

func (s *Server) day(w http.ResponseWriter, r *http.Request) {
	date := r.URL.Query().Get("date")
	if _, err := time.Parse("2006-01-02", date); err != nil {
		http.Error(w, "date must be YYYY-MM-DD", http.StatusBadRequest)
		return
	}
	noStore(w)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.col.Day(date))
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
