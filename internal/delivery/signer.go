package delivery

import "net/http"

// Signer adds authentication headers to an outgoing delivery request. M4
// provides an HMAC-SHA256 implementation; in M3 the dispatcher's signer is nil
// and no signature header is added.
type Signer interface {
	// Sign adds signature headers to h for a message with the given id,
	// unix-second timestamp, body, and per-endpoint secret.
	Sign(h http.Header, id string, timestamp int64, body, secret []byte)
}
