package delivery

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Header names used for signed deliveries. The scheme follows the
// Standard Webhooks specification (https://www.standardwebhooks.com): the
// signed content is "{id}.{timestamp}.{body}" and the signature header carries
// a space-separated list of "v1,<base64>" entries so secrets can be rotated.
const (
	HeaderID        = "Webhook-Id"
	HeaderTimestamp = "Webhook-Timestamp"
	HeaderSignature = "Webhook-Signature"

	sigVersion = "v1"
)

// Signer adds authentication headers to an outgoing delivery request.
type Signer interface {
	// Sign adds the signature header to h for a message with the given id,
	// unix-second timestamp, body, and per-endpoint secret.
	Sign(h http.Header, id string, timestamp int64, body, secret []byte)
}

// HMACSigner signs deliveries with HMAC-SHA256 over "{id}.{timestamp}.{body}".
type HMACSigner struct{}

// Sign implements Signer.
func (HMACSigner) Sign(h http.Header, id string, timestamp int64, body, secret []byte) {
	h.Set(HeaderSignature, sigVersion+","+computeSignature(id, timestamp, body, secret))
}

// computeSignature returns the base64 HMAC-SHA256 of the signed content.
func computeSignature(id string, timestamp int64, body, secret []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(id))
	mac.Write([]byte("."))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	mac.Write([]byte("."))
	mac.Write(body)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// Errors returned by Verify.
var (
	ErrMissingHeaders = errors.New("delivery: missing signature headers")
	ErrBadTimestamp   = errors.New("delivery: malformed timestamp")
	ErrStaleTimestamp = errors.New("delivery: timestamp outside tolerance")
	ErrNoMatch        = errors.New("delivery: no matching signature")
)

// Verify checks a received webhook's headers against a secret. It is the
// receiver-side counterpart to Sign, provided so integration tests (and
// consumers) can confirm signatures and enforce replay protection: a timestamp
// further than tolerance from now — in either direction — is rejected before
// the signature is even compared, so a captured request cannot be replayed
// later. The comparison is constant-time and accepts any of the space-separated
// signatures, easing secret rotation.
func Verify(h http.Header, body, secret []byte, tolerance time.Duration, now time.Time) error {
	id := h.Get(HeaderID)
	tsRaw := h.Get(HeaderTimestamp)
	sigHeader := h.Get(HeaderSignature)
	if id == "" || tsRaw == "" || sigHeader == "" {
		return ErrMissingHeaders
	}

	ts, err := strconv.ParseInt(tsRaw, 10, 64)
	if err != nil {
		return ErrBadTimestamp
	}
	delta := now.Sub(time.Unix(ts, 0))
	if delta < 0 {
		delta = -delta
	}
	if delta > tolerance {
		return ErrStaleTimestamp
	}

	expected := computeSignature(id, ts, body, secret)
	for _, part := range strings.Split(sigHeader, " ") {
		_, sig, ok := strings.Cut(part, ",")
		if !ok {
			continue
		}
		if hmac.Equal([]byte(sig), []byte(expected)) {
			return nil
		}
	}
	return ErrNoMatch
}
