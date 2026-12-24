package api

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"strings"

	"github.com/Vaidehi2502/webhook-delivery/internal/model"
	"github.com/Vaidehi2502/webhook-delivery/internal/store"
)

// signingSecretBytes is the entropy of a generated endpoint signing secret.
const signingSecretBytes = 32

type createEndpointRequest struct {
	URL         string `json:"url"`
	Description string `json:"description"`
}

// endpointView is the public representation of an endpoint. The signing secret
// is included only in the creation response.
type endpointView struct {
	model.Endpoint
	Secret string `json:"signing_secret,omitempty"`
}

func (s *Server) handleCreateEndpoint(w http.ResponseWriter, r *http.Request) {
	tenantID := tenantIDFromCtx(r.Context())

	var req createEndpointRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if err := validateWebhookURL(req.URL); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_url", err.Error())
		return
	}

	secret := make([]byte, signingSecretBytes)
	if _, err := rand.Read(secret); err != nil {
		s.log.Error("generate signing secret failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not create endpoint")
		return
	}

	ep, err := s.endpoints.CreateEndpoint(r.Context(), tenantID,
		strings.TrimSpace(req.URL), strings.TrimSpace(req.Description), secret)
	if err != nil {
		s.log.Error("create endpoint failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not create endpoint")
		return
	}

	writeJSON(w, http.StatusCreated, endpointView{
		Endpoint: ep,
		Secret:   base64.RawURLEncoding.EncodeToString(secret),
	})
}

func (s *Server) handleListEndpoints(w http.ResponseWriter, r *http.Request) {
	tenantID := tenantIDFromCtx(r.Context())
	eps, err := s.endpoints.ListEndpoints(r.Context(), tenantID)
	if err != nil {
		s.log.Error("list endpoints failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not list endpoints")
		return
	}
	views := make([]endpointView, 0, len(eps))
	for _, e := range eps {
		views = append(views, endpointView{Endpoint: e})
	}
	writeJSON(w, http.StatusOK, map[string]any{"endpoints": views})
}

func (s *Server) handleGetEndpoint(w http.ResponseWriter, r *http.Request) {
	tenantID := tenantIDFromCtx(r.Context())
	ep, err := s.endpoints.GetEndpoint(r.Context(), tenantID, r.PathValue("id"))
	if err != nil {
		if writeStoreError(w, err) {
			return
		}
		s.log.Error("get endpoint failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not fetch endpoint")
		return
	}
	writeJSON(w, http.StatusOK, endpointView{Endpoint: ep})
}

type updateEndpointRequest struct {
	URL         *string `json:"url"`
	Description *string `json:"description"`
	Disabled    *bool   `json:"disabled"`
}

func (s *Server) handleUpdateEndpoint(w http.ResponseWriter, r *http.Request) {
	tenantID := tenantIDFromCtx(r.Context())

	var req updateEndpointRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if req.URL != nil {
		if err := validateWebhookURL(*req.URL); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_url", err.Error())
			return
		}
		trimmed := strings.TrimSpace(*req.URL)
		req.URL = &trimmed
	}

	ep, err := s.endpoints.UpdateEndpoint(r.Context(), tenantID, r.PathValue("id"), store.EndpointUpdate{
		URL:         req.URL,
		Description: req.Description,
		Disabled:    req.Disabled,
	})
	if err != nil {
		if writeStoreError(w, err) {
			return
		}
		s.log.Error("update endpoint failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not update endpoint")
		return
	}
	writeJSON(w, http.StatusOK, endpointView{Endpoint: ep})
}

func (s *Server) handleDeleteEndpoint(w http.ResponseWriter, r *http.Request) {
	tenantID := tenantIDFromCtx(r.Context())
	err := s.endpoints.DeleteEndpoint(r.Context(), tenantID, r.PathValue("id"))
	if err != nil {
		if writeStoreError(w, err) {
			return
		}
		s.log.Error("delete endpoint failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not delete endpoint")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
