package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Vaidehi2502/webhook-delivery/internal/model"
)

// maxIdempotencyKeyLen bounds the client-supplied idempotency key.
const maxIdempotencyKeyLen = 255

type createEventRequest struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

type publishResponse struct {
	Event            model.Event      `json:"event"`
	Deliveries       []model.Delivery `json:"deliveries"`
	IdempotentReplay bool             `json:"idempotent_replay"`
}

// handleCreateEvent publishes an event and fans it out to the tenant's enabled
// endpoints. An optional Idempotency-Key header makes the publish safe to
// retry: the same key returns the original event without creating duplicates.
func (s *Server) handleCreateEvent(w http.ResponseWriter, r *http.Request) {
	tenantID := tenantIDFromCtx(r.Context())

	var req createEventRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	req.Type = strings.TrimSpace(req.Type)
	if req.Type == "" {
		writeError(w, http.StatusBadRequest, "invalid_type", "type is required")
		return
	}
	if len(req.Payload) == 0 || bytes.Equal(bytes.TrimSpace(req.Payload), []byte("null")) {
		writeError(w, http.StatusBadRequest, "invalid_payload", "payload is required")
		return
	}

	var idempotencyKey *string
	if k := strings.TrimSpace(r.Header.Get("Idempotency-Key")); k != "" {
		if len(k) > maxIdempotencyKeyLen {
			writeError(w, http.StatusBadRequest, "invalid_idempotency_key",
				"Idempotency-Key exceeds maximum length")
			return
		}
		idempotencyKey = &k
	}

	res, err := s.events.PublishEvent(r.Context(), tenantID, idempotencyKey, req.Type, req.Payload)
	if err != nil {
		if writeStoreError(w, err) {
			return
		}
		s.log.Error("publish event failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not publish event")
		return
	}

	status := http.StatusCreated
	if !res.Created {
		status = http.StatusOK
	}
	writeJSON(w, status, publishResponse{
		Event:            res.Event,
		Deliveries:       res.Deliveries,
		IdempotentReplay: !res.Created,
	})
}

// handleGetEvent returns an event and its deliveries.
func (s *Server) handleGetEvent(w http.ResponseWriter, r *http.Request) {
	tenantID := tenantIDFromCtx(r.Context())
	ev, deliveries, err := s.events.GetEvent(r.Context(), tenantID, r.PathValue("id"))
	if err != nil {
		if writeStoreError(w, err) {
			return
		}
		s.log.Error("get event failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not fetch event")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"event": ev, "deliveries": deliveries})
}
