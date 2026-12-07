package secrets

import (
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
)

func TestSealOpenRoundTrip(t *testing.T) {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	b, err := New(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := b.Seal("sk-test-123")
	if err != nil || !IsSealed(sealed) || strings.Contains(sealed, "sk-test-123") {
		t.Fatalf("seal failed: %q %v", sealed, err)
	}
	if again, _ := b.Seal(sealed); again != sealed {
		t.Fatal("sealing twice must not double-encrypt")
	}
	plain, err := b.Open(sealed)
	if err != nil || plain != "sk-test-123" {
		t.Fatalf("open: %q %v", plain, err)
	}
	if legacy, _ := b.Open("plain-legacy"); legacy != "plain-legacy" {
		t.Fatal("legacy plain values must pass through")
	}
	other := NewDevBox("different")
	if _, err := other.Open(sealed); err == nil {
		t.Fatal("wrong key must fail")
	}
}

func TestNewRejectsBadKeys(t *testing.T) {
	if _, err := New("not-base64!"); err == nil {
		t.Fatal("expected bad base64 to fail")
	}
	if _, err := New(base64.StdEncoding.EncodeToString([]byte("short"))); err == nil {
		t.Fatal("expected short key to fail")
	}
}
