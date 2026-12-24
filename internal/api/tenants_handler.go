package api

import (
	"net/http"
	"strings"
)

type createTenantRequest struct {
	Name string `json:"name"`
}

// handleCreateTenant creates a tenant (admin only).
func (s *Server) handleCreateTenant(w http.ResponseWriter, r *http.Request) {
	var req createTenantRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "invalid_name", "name is required")
		return
	}

	t, err := s.tenants.CreateTenant(r.Context(), req.Name)
	if err != nil {
		s.log.Error("create tenant failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not create tenant")
		return
	}
	writeJSON(w, http.StatusCreated, t)
}
