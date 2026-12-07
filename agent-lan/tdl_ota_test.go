package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestVerifyAndSaveTDLArtifact(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	payload := []byte("TALLY-TCP-BINARY-V13.18")
	sum := sha256.Sum256(payload)
	shaHex := hex.EncodeToString(sum[:])
	sig := ed25519.Sign(priv, tcpSigningMessage("13.18.2", shaHex))
	sigB64 := base64.StdEncoding.EncodeToString(sig)

	dir := t.TempDir()
	build := tdlBuildInfo{
		ID:           "b1",
		Version:      "13.18.2",
		SHA256Hex:    shaHex,
		SignatureB64: sigB64,
		Channel:      "STABLE",
	}

	installed, err := verifyAndSaveTDLArtifact(dir, build, payload, pubB64)
	if err != nil {
		t.Fatalf("expected valid artifact to succeed, got: %v", err)
	}
	gotBytes, err := os.ReadFile(installed)
	if err != nil || string(gotBytes) != string(payload) {
		t.Fatalf("installed artifact mismatch: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "current.json")); err != nil {
		t.Fatalf("expected current.json manifest: %v", err)
	}
	curBytes, err := os.ReadFile(filepath.Join(dir, "orderbeat-current.tcp"))
	if err != nil || string(curBytes) != string(payload) {
		t.Fatalf("expected orderbeat-current.tcp to match payload: %v", err)
	}

	// Tampered artifact must fail
	if _, err := verifyAndSaveTDLArtifact(dir, build, []byte("TAMPERED"), pubB64); err == nil {
		t.Fatalf("expected tampered payload to fail sha256 verification")
	}

	// Bad signature must fail
	badBuild := build
	badBuild.SignatureB64 = base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))
	if _, err := verifyAndSaveTDLArtifact(dir, badBuild, payload, pubB64); err == nil {
		t.Fatalf("expected invalid signature to fail verification")
	}
}
