package licensing

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
	"time"
)

func TestSignVerifyAndStatusLifecycle(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}

	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	payload := Payload{
		LicenseID:       "LIC-ACME-2026",
		CompanyID:       "00000000-0000-0000-0000-000000000001",
		CustomerName:    "Acme Distribution Pvt Ltd",
		DeploymentMode:  ModeOnPremConnected,
		PlanTier:        "ENTERPRISE",
		MaxCompanies:    3,
		MaxActiveUsers:  25,
		Entitlements:    map[string]bool{"ai_enabled": true, "fy_split_enabled": true},
		AIKeyMode:       "MANAGED_GATEWAY",
		IssuedAt:        now.Add(-24 * time.Hour),
		ExpiresAt:       now.Add(30 * 24 * time.Hour),
		GracePeriodDays: 14,
	}

	tok, err := SignPayload(priv, payload)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	got, err := VerifyToken(pub, tok)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if got.LicenseID != payload.LicenseID || got.MaxActiveUsers != 25 {
		t.Fatalf("unexpected payload: %+v", got)
	}

	// Tampering with token must fail signature verification.
	suffix := "AA"
	if tok[len(tok)-2:] == "AA" {
		suffix = "BB"
	}
	tampered := tok[:len(tok)-2] + suffix
	if _, err := VerifyToken(pub, tampered); !errors.Is(err, ErrInvalidSignature) && !errors.Is(err, ErrMalformedToken) {
		t.Fatalf("expected signature error for tampered token, got %v", err)
	}

	// Active window
	st, err := EvaluateStatus(*got, now, now.Add(-1*time.Hour))
	if err != nil || st != StatusActive {
		t.Fatalf("expected ACTIVE, got %s (%v)", st, err)
	}

	// Grace period (5 days past expiry, within 14-day grace)
	st, err = EvaluateStatus(*got, got.ExpiresAt.Add(5*24*time.Hour), now)
	if err != nil || st != StatusGracePeriod {
		t.Fatalf("expected GRACE_PERIOD, got %s (%v)", st, err)
	}

	// Expired beyond grace period
	st, err = EvaluateStatus(*got, got.ExpiresAt.Add(15*24*time.Hour), now)
	if err != nil || st != StatusReadOnlyExpired {
		t.Fatalf("expected READ_ONLY_EXPIRED, got %s (%v)", st, err)
	}

	// OS clock rollback tamper check
	st, err = EvaluateStatus(*got, now.Add(-2*time.Hour), now)
	if !errors.Is(err, ErrClockRollback) || st != StatusReadOnlyExpired {
		t.Fatalf("expected ErrClockRollback, got %s (%v)", st, err)
	}

	// Seat capacity check
	if err := CheckSeatCapacity(*got, 24); err != nil {
		t.Fatalf("expected 24/25 seats allowed, got %v", err)
	}
	if err := CheckSeatCapacity(*got, 25); !errors.Is(err, ErrSeatLimitReached) {
		t.Fatalf("expected ErrSeatLimitReached at 25/25, got %v", err)
	}
}
