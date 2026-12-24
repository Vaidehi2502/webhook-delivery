package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/Vaidehi2502/webhook-delivery/internal/store"
)

// maxBodyBytes caps request bodies to protect the server from oversized input.
const maxBodyBytes = 1 << 20 // 1 MiB

// errorResponse is the uniform error envelope.
type errorResponse struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	var resp errorResponse
	resp.Error.Code = code
	resp.Error.Message = msg
	writeJSON(w, status, resp)
}

// writeStoreError maps store sentinel errors to HTTP responses.
func writeStoreError(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "resource not found")
		return true
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "resource already exists")
		return true
	default:
		return false
	}
}

// errEmptyBody signals that the request had no body. Handlers decide whether
// that is acceptable (e.g. an optional-field request).
var errEmptyBody = errors.New("empty request body")

// decodeJSON reads and strictly decodes a JSON request body into v.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return errEmptyBody
		}
		return err
	}
	// Reject trailing content after the first JSON value.
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}
