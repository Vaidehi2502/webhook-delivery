package auth

import (
	"strings"
	"testing"
)

func TestGenerateKey(t *testing.T) {
	k, err := GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	if !strings.HasPrefix(k.Plaintext, keyScheme) {
		t.Fatalf("plaintext %q missing scheme %q", k.Plaintext, keyScheme)
	}
	if k.Prefix != k.Plaintext[:prefixLen] {
		t.Fatalf("prefix %q is not the leading %d chars of %q", k.Prefix, prefixLen, k.Plaintext)
	}
	if len(k.Hash) != 32 {
		t.Fatalf("hash length = %d, want 32", len(k.Hash))
	}
}

func TestGenerateKeyUnique(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		k, err := GenerateKey()
		if err != nil {
			t.Fatal(err)
		}
		if seen[k.Plaintext] {
			t.Fatalf("duplicate key generated: %q", k.Plaintext)
		}
		seen[k.Plaintext] = true
	}
}

func TestMatches(t *testing.T) {
	k, _ := GenerateKey()
	if !Matches(k.Plaintext, k.Hash) {
		t.Fatal("Matches returned false for the correct key")
	}
	if Matches(k.Plaintext+"x", k.Hash) {
		t.Fatal("Matches returned true for a wrong key")
	}
}

func TestPrefixOf(t *testing.T) {
	k, _ := GenerateKey()
	got, err := PrefixOf(k.Plaintext)
	if err != nil {
		t.Fatalf("PrefixOf: %v", err)
	}
	if got != k.Prefix {
		t.Fatalf("PrefixOf = %q, want %q", got, k.Prefix)
	}

	for _, bad := range []string{"", "nope", "whsk_", keyScheme + "ab"} {
		if _, err := PrefixOf(bad); err == nil {
			t.Fatalf("PrefixOf(%q) = nil error, want error", bad)
		}
	}
}

func TestMatchesConst(t *testing.T) {
	if !MatchesConst("abc", "abc") {
		t.Fatal("MatchesConst should match equal strings")
	}
	if MatchesConst("abc", "abd") {
		t.Fatal("MatchesConst should not match different strings")
	}
}
