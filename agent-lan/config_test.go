package main

import "testing"

func TestValidateConfigRejectsDemoDefaults(t *testing.T) {
	t.Setenv("AGENT_DEV", "")
	for _, k := range []string{"CLOUD_API_URL", "COMPANY_ID", "AGENT_LAN_TOKEN", "TALLY_COMPANY_NAME", "TALLY_COMPANY_GUID"} {
		t.Setenv(k, "")
	}
	if err := validateConfig(loadConfig()); err == nil {
		t.Fatal("expected missing settings to be rejected outside dev mode")
	}

	ok := Config{CloudBaseURL: "https://api.example.in", CompanyID: "c1", AgentToken: "qsa_real", CompanyName: "X", CompanyGUID: "G"}
	if err := validateConfig(ok); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	plain := ok
	plain.CloudBaseURL = "http://api.example.in"
	if err := validateConfig(plain); err == nil {
		t.Fatal("expected plain http cloud URL to be rejected outside dev mode")
	}
	devTok := ok
	devTok.AgentToken = "dev-lan-token"
	if err := validateConfig(devTok); err == nil {
		t.Fatal("expected dev agent token to be rejected outside dev mode")
	}
}

func TestTrustedTDLKeyNeverFromServer(t *testing.T) {
	prev := embeddedTDLPublicKeyB64
	t.Cleanup(func() { embeddedTDLPublicKeyB64 = prev })

	embeddedTDLPublicKeyB64 = ""
	if k := trustedTDLPublicKey(Config{}); k != "" {
		t.Fatalf("expected no trusted key, got %q", k)
	}
	embeddedTDLPublicKeyB64 = "built-in"
	if k := trustedTDLPublicKey(Config{}); k != "built-in" {
		t.Fatalf("expected built-in key, got %q", k)
	}
	if k := trustedTDLPublicKey(Config{TDLPublicKeyB64: "operator"}); k != "operator" {
		t.Fatalf("expected operator key to win, got %q", k)
	}
}
