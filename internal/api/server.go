// Package api wires the HTTP server for the webhook delivery service.
//
// M0 exposes only operational endpoints (liveness, readiness, version).
// Business endpoints (events, endpoints, deliveries, replay, DLQ, metrics)
// are added in later milestones.
package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/Vaidehi2502/webhook-delivery/internal/version"
)

// ReadinessCheck reports whether a dependency is ready to serve traffic.
// Later milestones register Postgres and Redis checks here.
type ReadinessCheck struct {
	Name  string
	Check func(context.Context) error
}

// Server holds the HTTP handler and its dependencies.
type Server struct {
	log    *slog.Logger
	mux    *http.ServeMux
	checks []ReadinessCheck
}

// New constructs a Server with operational routes registered.
func New(log *slog.Logger, checks ...ReadinessCheck) *Server {
	s := &Server{
		log:    log,
		mux:    http.NewServeMux(),
		checks: checks,
	}
	s.routes()
	return s
}

// Handler returns the root http.Handler (wrapped with request logging).
func (s *Server) Handler() http.Handler {
	return s.recoverer(s.requestLogger(s.mux))
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /readyz", s.handleReadyz)
	s.mux.HandleFunc("GET /version", s.handleVersion)
}

// handleHealthz is liveness: the process is up and serving.
func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleReadyz is readiness: all registered dependency checks pass.
func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	results := make(map[string]string, len(s.checks))
	ready := true
	for _, c := range s.checks {
		if err := c.Check(ctx); err != nil {
			ready = false
			results[c.Name] = err.Error()
			continue
		}
		results[c.Name] = "ok"
	}

	status := http.StatusOK
	if !ready {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, map[string]any{"ready": ready, "checks": results})
}

func (s *Server) handleVersion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"version": version.Version,
		"commit":  version.Commit,
		"date":    version.Date,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
