package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Vaidehi2502/webhook-delivery/internal/auth"
	"github.com/Vaidehi2502/webhook-delivery/internal/store"
)

type ctxKey int

const (
	ctxTenantID ctxKey = iota
	ctxKeyID
)

// tenantIDFromCtx returns the authenticated tenant id, or "" if unauthenticated.
func tenantIDFromCtx(ctx context.Context) string {
	id, _ := ctx.Value(ctxTenantID).(string)
	return id
}

// bearerToken extracts the token from an "Authorization: Bearer <token>" header.
func bearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return "", false
	}
	return strings.TrimSpace(h[len(prefix):]), true
}

// requireAdmin gates bootstrap routes behind the static admin token.
func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.adminToken == "" {
			writeError(w, http.StatusServiceUnavailable, "admin_disabled",
				"admin endpoints are disabled (WDS_ADMIN_TOKEN not set)")
			return
		}
		tok, ok := bearerToken(r)
		if !ok || !auth.MatchesConst(tok, s.adminToken) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid admin credentials")
			return
		}
		next(w, r)
	}
}

// requireTenant authenticates a tenant by API key and injects its id into the
// request context.
func (s *Server) requireTenant(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok, ok := bearerToken(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized", "missing api key")
			return
		}
		prefix, err := auth.PrefixOf(tok)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid api key")
			return
		}

		key, err := s.keys.GetAPIKeyByPrefix(r.Context(), prefix)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid api key")
			return
		}
		if err != nil {
			s.log.Error("api key lookup failed", "error", err)
			writeError(w, http.StatusInternalServerError, "internal", "authentication failed")
			return
		}
		// Reject revoked keys and verify the hash in constant time. Both the
		// not-found and mismatch paths return the same opaque 401.
		if key.Revoked() || !auth.Matches(tok, key.Hash) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid api key")
			return
		}

		// Best-effort last-used bookkeeping; never blocks the request.
		go func(id string) {
			_ = s.keys.TouchAPIKey(context.Background(), id)
		}(key.ID)

		ctx := context.WithValue(r.Context(), ctxTenantID, key.TenantID)
		ctx = context.WithValue(ctx, ctxKeyID, key.ID)
		next(w, r.WithContext(ctx))
	}
}
