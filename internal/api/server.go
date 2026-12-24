// Package api wires the HTTP server for the webhook delivery service.
//
// M1 adds tenant, API-key, and endpoint management on top of the M0
// operational endpoints. Publish, delivery, signing and metrics follow in
// later milestones.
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
type ReadinessCheck struct {
	Name  string
	Check func(context.Context) error
}

// Deps are the server's injected dependencies.
type Deps struct {
	Log        *slog.Logger
	Tenants    TenantRepo
	Keys       APIKeyRepo
	Endpoints  EndpointRepo
	Events     EventRepo
	Deliveries DeliveryRepo
	AdminToken string
	Checks     []ReadinessCheck
	// Metrics, when non-nil, is served (without auth) at GET /metrics.
	Metrics http.Handler
}

// Server holds the HTTP handler and its dependencies.
type Server struct {
	log        *slog.Logger
	mux        *http.ServeMux
	tenants    TenantRepo
	keys       APIKeyRepo
	endpoints  EndpointRepo
	events     EventRepo
	deliveries DeliveryRepo
	adminToken string
	checks     []ReadinessCheck
	metrics    http.Handler
}

// New constructs a Server with all routes registered.
func New(d Deps) *Server {
	s := &Server{
		log:        d.Log,
		mux:        http.NewServeMux(),
		tenants:    d.Tenants,
		keys:       d.Keys,
		endpoints:  d.Endpoints,
		events:     d.Events,
		deliveries: d.Deliveries,
		adminToken: d.AdminToken,
		checks:     d.Checks,
		metrics:    d.Metrics,
	}
	s.routes()
	return s
}

// Handler returns the root http.Handler (wrapped with logging and recovery).
func (s *Server) Handler() http.Handler {
	return s.recoverer(s.requestLogger(s.mux))
}

func (s *Server) routes() {
	// Operational.
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /readyz", s.handleReadyz)
	s.mux.HandleFunc("GET /version", s.handleVersion)

	// Admin (static admin token): tenant + API-key bootstrap.
	s.mux.HandleFunc("POST /v1/tenants", s.requireAdmin(s.handleCreateTenant))
	s.mux.HandleFunc("POST /v1/tenants/{tenantID}/api-keys", s.requireAdmin(s.handleCreateAPIKey))
	s.mux.HandleFunc("GET /v1/tenants/{tenantID}/api-keys", s.requireAdmin(s.handleListAPIKeys))
	s.mux.HandleFunc("DELETE /v1/tenants/{tenantID}/api-keys/{keyID}", s.requireAdmin(s.handleRevokeAPIKey))

	// Operational: Prometheus metrics (no auth), when configured.
	if s.metrics != nil {
		s.mux.Handle("GET /metrics", s.metrics)
	}

	// Tenant (API key): publishing.
	s.mux.HandleFunc("POST /v1/events", s.requireTenant(s.handleCreateEvent))
	s.mux.HandleFunc("GET /v1/events/{id}", s.requireTenant(s.handleGetEvent))

	// Tenant (API key): delivery inspection, dead-letter queue and replay.
	s.mux.HandleFunc("GET /v1/deliveries", s.requireTenant(s.handleListDeliveries))
	s.mux.HandleFunc("GET /v1/deliveries/{id}", s.requireTenant(s.handleGetDelivery))
	s.mux.HandleFunc("POST /v1/deliveries/{id}/replay", s.requireTenant(s.handleReplayDelivery))
	s.mux.HandleFunc("POST /v1/deliveries/replay-dead", s.requireTenant(s.handleReplayDeadDeliveries))

	// Tenant (API key): endpoint management.
	s.mux.HandleFunc("POST /v1/endpoints", s.requireTenant(s.handleCreateEndpoint))
	s.mux.HandleFunc("GET /v1/endpoints", s.requireTenant(s.handleListEndpoints))
	s.mux.HandleFunc("GET /v1/endpoints/{id}", s.requireTenant(s.handleGetEndpoint))
	s.mux.HandleFunc("PATCH /v1/endpoints/{id}", s.requireTenant(s.handleUpdateEndpoint))
	s.mux.HandleFunc("DELETE /v1/endpoints/{id}", s.requireTenant(s.handleDeleteEndpoint))
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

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
