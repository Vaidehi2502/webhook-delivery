package api

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/Vaidehi2502/webhook-delivery/internal/model"
	"github.com/Vaidehi2502/webhook-delivery/internal/store"
)

const (
	defaultDeliveryLimit = 50
	maxDeliveryLimit     = 200
)

// validDeliveryStatuses is the set accepted by the ?status filter.
var validDeliveryStatuses = map[string]bool{
	string(model.DeliveryPending):   true,
	string(model.DeliveryInFlight):  true,
	string(model.DeliverySucceeded): true,
	string(model.DeliveryDead):      true,
}

// handleListDeliveries lists a tenant's deliveries, optionally filtered by
// status (e.g. status=dead to inspect the dead-letter queue) and endpoint,
// with limit/offset paging.
func (s *Server) handleListDeliveries(w http.ResponseWriter, r *http.Request) {
	tenantID := tenantIDFromCtx(r.Context())
	q := r.URL.Query()

	status := q.Get("status")
	if status != "" && !validDeliveryStatuses[status] {
		writeError(w, http.StatusBadRequest, "invalid_status",
			"status must be one of pending, in_flight, succeeded, dead")
		return
	}

	limit, err := parseLimit(q.Get("limit"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_limit", err.Error())
		return
	}
	offset, err := parseOffset(q.Get("offset"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_offset", err.Error())
		return
	}

	deliveries, err := s.deliveries.ListDeliveries(r.Context(), tenantID, store.DeliveryFilter{
		Status:     status,
		EndpointID: q.Get("endpoint_id"),
		Limit:      limit,
		Offset:     offset,
	})
	if err != nil {
		s.log.Error("list deliveries failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not list deliveries")
		return
	}
	if deliveries == nil {
		deliveries = []model.Delivery{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deliveries": deliveries,
		"limit":      limit,
		"offset":     offset,
	})
}

// handleGetDelivery returns a single delivery by id.
func (s *Server) handleGetDelivery(w http.ResponseWriter, r *http.Request) {
	tenantID := tenantIDFromCtx(r.Context())
	d, err := s.deliveries.GetDelivery(r.Context(), tenantID, r.PathValue("id"))
	if err != nil {
		if writeStoreError(w, err) {
			return
		}
		s.log.Error("get delivery failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not fetch delivery")
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// handleReplayDelivery requeues a terminal delivery for another round of
// attempts.
func (s *Server) handleReplayDelivery(w http.ResponseWriter, r *http.Request) {
	tenantID := tenantIDFromCtx(r.Context())
	d, err := s.deliveries.ReplayDelivery(r.Context(), tenantID, r.PathValue("id"))
	if err != nil {
		if writeStoreError(w, err) {
			return
		}
		s.log.Error("replay delivery failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not replay delivery")
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// handleReplayDeadDeliveries requeues all of a tenant's dead deliveries,
// optionally limited to one endpoint via ?endpoint_id.
func (s *Server) handleReplayDeadDeliveries(w http.ResponseWriter, r *http.Request) {
	tenantID := tenantIDFromCtx(r.Context())
	n, err := s.deliveries.ReplayDeadDeliveries(r.Context(), tenantID, r.URL.Query().Get("endpoint_id"))
	if err != nil {
		s.log.Error("replay dead deliveries failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not replay dead deliveries")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"replayed": n})
}

func parseLimit(raw string) (int, error) {
	if raw == "" {
		return defaultDeliveryLimit, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("limit must be a positive integer")
	}
	if n > maxDeliveryLimit {
		n = maxDeliveryLimit
	}
	return n, nil
}

func parseOffset(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("offset must be a non-negative integer")
	}
	return n, nil
}
