package secretbox

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func newTestKey(t *testing.T) string {
	t.Helper()
	k := make([]byte, KeyBytes)
	if _, err := rand.Read(k); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return base64.StdEncoding.EncodeToString(k)
}

func TestRoundTrip(t *testing.T) {
	c, err := New(newTestKey(t))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	plain := []byte("whsec_super_secret_value")
	ct, err := c.Seal(plain)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if bytes.Contains(ct, plain) {
		t.Fatal("ciphertext contains plaintext")
	}
	got, err := c.Open(ct)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("round trip = %q, want %q", got, plain)
	}
}

func TestSealIsNonDeterministic(t *testing.T) {
	c, _ := New(newTestKey(t))
	a, _ := c.Seal([]byte("x"))
	b, _ := c.Seal([]byte("x"))
	if bytes.Equal(a, b) {
		t.Fatal("two seals of the same plaintext are identical; nonce not random")
	}
}

func TestOpenRejectsTamper(t *testing.T) {
	c, _ := New(newTestKey(t))
	ct, _ := c.Seal([]byte("hello"))
	ct[len(ct)-1] ^= 0xff // flip a bit in the tag
	if _, err := c.Open(ct); err != ErrInvalidCiphertext {
		t.Fatalf("Open tampered = %v, want ErrInvalidCiphertext", err)
	}
}

func TestOpenRejectsWrongKey(t *testing.T) {
	c1, _ := New(newTestKey(t))
	c2, _ := New(newTestKey(t))
	ct, _ := c1.Seal([]byte("hello"))
	if _, err := c2.Open(ct); err != ErrInvalidCiphertext {
		t.Fatalf("Open wrong key = %v, want ErrInvalidCiphertext", err)
	}
}

func TestOpenRejectsShort(t *testing.T) {
	c, _ := New(newTestKey(t))
	if _, err := c.Open([]byte{1, 2, 3}); err != ErrInvalidCiphertext {
		t.Fatalf("Open short = %v, want ErrInvalidCiphertext", err)
	}
}

func TestNewKeyErrors(t *testing.T) {
	if _, err := New("not base64!!!"); err == nil {
		t.Fatal("expected error for invalid base64 key")
	}
	short := base64.StdEncoding.EncodeToString(make([]byte, 16))
	if _, err := New(short); err == nil {
		t.Fatal("expected error for wrong-length key")
	}
}

func TestPassthrough(t *testing.T) {
	var c Cipher = Passthrough{}
	ct, _ := c.Seal([]byte("abc"))
	if string(ct) != "abc" {
		t.Fatalf("passthrough Seal = %q", ct)
	}
	got, _ := c.Open(ct)
	if string(got) != "abc" {
		t.Fatalf("passthrough Open = %q", got)
	}
}
