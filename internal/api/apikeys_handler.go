package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/Vaidehi2502/webhook-delivery/internal/auth"
	"github.com/Vaidehi2502/webhook-delivery/internal/model"
	"github.com/Vaidehi2502/webhook-delivery/internal/store"
)

type createAPIKeyRequest struct {
	Name string `json:"name"`
}

// apiKeyView is the public representation of a key (never includes the hash).
type apiKeyView struct {
	model.APIKey
	// Key is the plaintext token, present only in the creation response.
	Key string `json:"key,omitempty"`
}

// handleCreateAPIKey mints a new key for a tenant (admin only). The plaintext
// key is returned exactly once.
func (s *Server) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	tenantID := r.PathValue("tenantID")

	// Ensure the tenant exists so we return 404 rather than a dangling key.
	if _, err := s.tenants.GetTenant(r.Context(), tenantID); err != nil {
		if writeStoreError(w, err) {
			return
		}
		s.log.Error("get tenant failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not create key")
		return
	}

	var req createAPIKeyRequest
	if err := decodeJSON(w, r, &req); err != nil && !errors.Is(err, errEmptyBody) {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}

	gen, err := auth.GenerateKey()
	if err != nil {
		s.log.Error("generate key failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not create key")
		return
	}

	key, err := s.keys.CreateAPIKey(r.Context(), tenantID, strings.TrimSpace(req.Name), gen.Prefix, gen.Hash)
	if err != nil {
		if writeStoreError(w, err) {
			return
		}
		s.log.Error("create key failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not create key")
		return
	}
	writeJSON(w, http.StatusCreated, apiKeyView{APIKey: key, Key: gen.Plaintext})
}

// handleListAPIKeys lists a tenant's keys (admin only), without secrets.
func (s *Server) handleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	tenantID := r.PathValue("tenantID")
	keys, err := s.keys.ListAPIKeys(r.Context(), tenantID)
	if err != nil {
		s.log.Error("list keys failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not list keys")
		return
	}
	views := make([]apiKeyView, 0, len(keys))
	for _, k := range keys {
		views = append(views, apiKeyView{APIKey: k})
	}
	writeJSON(w, http.StatusOK, map[string]any{"api_keys": views})
}

// handleRevokeAPIKey revokes a tenant's key (admin only).
func (s *Server) handleRevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	tenantID := r.PathValue("tenantID")
	keyID := r.PathValue("keyID")
	err := s.keys.RevokeAPIKey(r.Context(), tenantID, keyID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "api key not found")
			return
		}
		s.log.Error("revoke key failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not revoke key")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
