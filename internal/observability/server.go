// Package observability exposes a small, dependency-free HTTP surface that
// answers the questions an operator asks first: is the process alive, is any
// node actually serving traffic, which panel/core version is running, and which
// nodes are queued waiting for their panel.
//
// It is deliberately read-only and disabled by default: XrayX ships into nodes
// where nothing else listens on a management port, so the operator opts in with
// an explicit listen address.
package observability

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sort"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
)

// Snapshot is the status document served by /status and friends.
type Snapshot struct {
	Version       string    `json:"version"`
	XrayCore      string    `json:"xray_core"`
	StartedAt     time.Time `json:"started_at"`
	UptimeSeconds int64     `json:"uptime_seconds"`
	Running       bool      `json:"running"`
	Nodes         []Node    `json:"nodes"`
}

// Node is the per-node view of the runtime.
type Node struct {
	PanelType string `json:"panel_type"`
	PanelHost string `json:"panel_host"`
	NodeID    int    `json:"node_id"`
	Tag       string `json:"tag,omitempty"`
	State     string `json:"state"` // running | pending | failed
	Attempts  int    `json:"attempts,omitempty"`
	LastError string `json:"last_error,omitempty"`
}

// SnapshotFunc returns the current runtime snapshot.
type SnapshotFunc func() Snapshot

// Server serves the health/status endpoints.
type Server struct {
	mu        sync.Mutex
	listener  net.Listener
	server    *http.Server
	addr      string
	snapshot  SnapshotFunc
	startedAt time.Time
	closeOnce sync.Once
}

// New builds a server that reads its state from snapshot.
func New(snapshot SnapshotFunc) *Server {
	return &Server{snapshot: snapshot, startedAt: time.Now()}
}

// Start binds addr and serves in the background.
//
// Path is the base path of the status document; "/healthz", "/readyz" and
// "/metrics" are always served next to it so probes do not depend on the
// configured path.
func (s *Server) Start(addr, path string) error {
	if addr == "" {
		return nil
	}
	if path == "" {
		path = "/status"
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/readyz", s.handleReady)
	mux.HandleFunc("/metrics", s.handleMetrics)
	mux.HandleFunc(path, s.handleStatus)

	// The server is fully constructed before it is published, and the serving
	// goroutine only touches its own locals. Reading the struct fields from the
	// goroutine races with Close, which is what the race detector reported on the
	// first CI run.
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	boundAddr := listener.Addr().String()

	s.mu.Lock()
	s.listener = listener
	s.addr = boundAddr
	s.server = srv
	s.mu.Unlock()

	go func() {
		if err := srv.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.WithField("component", "observability").Errorf("status server stopped: %v", err)
		}
	}()
	log.WithFields(log.Fields{"component": "observability", "addr": boundAddr, "path": path}).
		Info("status endpoint started")
	return nil
}

// Close stops the server. It is idempotent and safe before Start.
func (s *Server) Close() error {
	var err error
	s.closeOnce.Do(func() {
		s.mu.Lock()
		server := s.server
		addr := s.addr
		s.server = nil
		s.listener = nil
		s.mu.Unlock()

		if server == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if closeErr := server.Shutdown(ctx); closeErr != nil {
			err = fmt.Errorf("shutdown status server: %w", closeErr)
			return
		}
		if addr != "" {
			log.WithFields(log.Fields{"component": "observability", "addr": addr}).
				Debug("status endpoint stopped")
		}
	})
	return err
}

// Addr returns the bound address (useful for tests and for :0 listeners).
func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addr
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

// handleReady reports 503 until at least one node is running, so a load balancer
// does not send probes to a process that is alive but has no working node.
func (s *Server) handleReady(w http.ResponseWriter, _ *http.Request) {
	snap := s.currentSnapshot()
	running := 0
	for _, node := range snap.Nodes {
		if node.State == "running" {
			running++
		}
	}
	if !snap.Running || running == 0 {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status":  "not ready",
			"nodes":   len(snap.Nodes),
			"running": running,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready", "running": running})
}

func (s *Server) handleStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.currentSnapshot())
}

// handleMetrics renders a minimal Prometheus text exposition. It intentionally
// avoids a client library: the status endpoint must not add dependencies or
// allocations to the proxy hot path.
func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	snap := s.currentSnapshot()

	states := map[string]int{}
	for _, node := range snap.Nodes {
		states[node.State]++
	}
	stateNames := make([]string, 0, len(states))
	for name := range states {
		stateNames = append(stateNames, name)
	}
	sort.Strings(stateNames)

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprintf(w, "# HELP xrayx_build_info Build information of this XrayX process.\n")
	fmt.Fprintf(w, "# TYPE xrayx_build_info gauge\n")
	fmt.Fprintf(w, "xrayx_build_info{version=%q,xray_core=%q} 1\n", snap.Version, snap.XrayCore)
	fmt.Fprintf(w, "# HELP xrayx_uptime_seconds Process uptime in seconds.\n")
	fmt.Fprintf(w, "# TYPE xrayx_uptime_seconds gauge\n")
	fmt.Fprintf(w, "xrayx_uptime_seconds %d\n", snap.UptimeSeconds)
	fmt.Fprintf(w, "# HELP xrayx_nodes Number of configured nodes by state.\n")
	fmt.Fprintf(w, "# TYPE xrayx_nodes gauge\n")
	for _, state := range stateNames {
		fmt.Fprintf(w, "xrayx_nodes{state=%q} %d\n", state, states[state])
	}
}

func (s *Server) currentSnapshot() Snapshot {
	snap := Snapshot{StartedAt: s.startedAt}
	if s.snapshot != nil {
		snap = s.snapshot()
	}
	if snap.Nodes == nil {
		// Always render a list, so consumers never have to special-case null.
		snap.Nodes = []Node{}
	}
	return snap
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(payload)
}
