package delivery

import (
	"net/http"
	"strconv"
	"testing"
	"time"
)

func TestHMACSignAndVerify(t *testing.T) {
	var s Signer = HMACSigner{}
	h := http.Header{}
	id := "evt_123"
	ts := time.Now().Unix()
	body := []byte(`{"hello":"world"}`)
	secret := []byte("whsec_test")

	// The dispatcher sets Id and Timestamp; the signer sets the signature.
	h.Set(HeaderID, id)
	h.Set(HeaderTimestamp, strconv.FormatInt(ts, 10))
	s.Sign(h, id, ts, body, secret)

	if got := h.Get(HeaderSignature); got == "" || got[:3] != "v1," {
		t.Fatalf("signature header = %q, want a v1, prefix", got)
	}
	if err := Verify(h, body, secret, time.Minute, time.Now()); err != nil {
		t.Fatalf("Verify = %v, want nil", err)
	}
}

func TestVerifyRejectsWrongSecret(t *testing.T) {
	h := signed(t, "evt", time.Now().Unix(), []byte("body"), []byte("right"))
	if err := Verify(h, []byte("body"), []byte("wrong"), time.Minute, time.Now()); err != ErrNoMatch {
		t.Fatalf("Verify wrong secret = %v, want ErrNoMatch", err)
	}
}

func TestVerifyRejectsTamperedBody(t *testing.T) {
	secret := []byte("s")
	h := signed(t, "evt", time.Now().Unix(), []byte("original"), secret)
	if err := Verify(h, []byte("tampered"), secret, time.Minute, time.Now()); err != ErrNoMatch {
		t.Fatalf("Verify tampered body = %v, want ErrNoMatch", err)
	}
}

// Replay protection: a signature that was valid an hour ago is rejected once it
// falls outside the tolerance window, in either direction.
func TestVerifyRejectsReplay(t *testing.T) {
	secret := []byte("s")
	signedAt := time.Unix(1_700_000_000, 0)
	h := signed(t, "evt", signedAt.Unix(), []byte("body"), secret)

	tolerance := 5 * time.Minute
	// Signature is cryptographically valid but stale.
	later := signedAt.Add(time.Hour)
	if err := Verify(h, []byte("body"), secret, tolerance, later); err != ErrStaleTimestamp {
		t.Fatalf("replay (future) = %v, want ErrStaleTimestamp", err)
	}
	earlier := signedAt.Add(-time.Hour)
	if err := Verify(h, []byte("body"), secret, tolerance, earlier); err != ErrStaleTimestamp {
		t.Fatalf("replay (past) = %v, want ErrStaleTimestamp", err)
	}
	// Within tolerance it still verifies.
	if err := Verify(h, []byte("body"), secret, tolerance, signedAt.Add(time.Minute)); err != nil {
		t.Fatalf("within tolerance = %v, want nil", err)
	}
}

func TestVerifyMissingHeaders(t *testing.T) {
	if err := Verify(http.Header{}, nil, []byte("s"), time.Minute, time.Now()); err != ErrMissingHeaders {
		t.Fatalf("Verify no headers = %v, want ErrMissingHeaders", err)
	}
}

func TestVerifyBadTimestamp(t *testing.T) {
	h := http.Header{}
	h.Set(HeaderID, "e")
	h.Set(HeaderTimestamp, "not-a-number")
	h.Set(HeaderSignature, "v1,abc")
	if err := Verify(h, nil, []byte("s"), time.Minute, time.Now()); err != ErrBadTimestamp {
		t.Fatalf("Verify bad ts = %v, want ErrBadTimestamp", err)
	}
}

// signed builds headers as the dispatcher + signer would.
func signed(t *testing.T, id string, ts int64, body, secret []byte) http.Header {
	t.Helper()
	h := http.Header{}
	h.Set(HeaderID, id)
	h.Set(HeaderTimestamp, strconv.FormatInt(ts, 10))
	HMACSigner{}.Sign(h, id, ts, body, secret)
	return h
}
