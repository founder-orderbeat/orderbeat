package licensing

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	StatusActive          = "ACTIVE"
	StatusGracePeriod     = "GRACE_PERIOD"
	StatusReadOnlyExpired = "READ_ONLY_EXPIRED"

	ModeSaaS            = "SAAS"
	ModeOnPremConnected = "ONPREM_CONNECTED"
	ModeOnPremAirGapped = "ONPREM_AIRGAPPED"
)

var (
	ErrMalformedToken   = errors.New("malformed license token")
	ErrInvalidSignature = errors.New("invalid ed25519 license signature")
	ErrClockRollback    = errors.New("system clock rollback detected before last_verified_at")
	ErrSeatLimitReached = errors.New("active user seat limit reached for license")
)

type Payload struct {
	LicenseID           string          `json:"license_id"`
	CompanyID           string          `json:"company_id"`
	CustomerName        string          `json:"customer_name"`
	DeploymentMode      string          `json:"deployment_mode"`
	PlanTier            string          `json:"plan_tier"`
	TallyCompanyGUID    string          `json:"tally_company_guid,omitempty"`
	HardwareFingerprint string          `json:"hardware_fingerprint,omitempty"`
	MaxCompanies        int             `json:"max_companies"`
	MaxActiveUsers      int             `json:"max_active_users"`
	Entitlements        map[string]bool `json:"entitlements"`
	AIKeyMode           string          `json:"ai_key_mode"`
	IssuedAt            time.Time       `json:"issued_at"`
	ExpiresAt           time.Time       `json:"expires_at"`
	GracePeriodDays     int             `json:"grace_period_days"`
}

// SignPayload creates a compact Ed25519-signed license token (`qsl1.<base64url-payload>.<base64url-sig>`).
func SignPayload(priv ed25519.PrivateKey, p Payload) (string, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(raw)
	sig := ed25519.Sign(priv, []byte(payloadB64))
	sigB64 := base64.RawURLEncoding.EncodeToString(sig)
	return "qsl1." + payloadB64 + "." + sigB64, nil
}

// VerifyToken verifies an Ed25519-signed license token against the embedded public key.
func VerifyToken(pub ed25519.PublicKey, token string) (*Payload, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 || parts[0] != "qsl1" {
		return nil, ErrMalformedToken
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, ErrMalformedToken
	}
	if len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, []byte(parts[1]), sig) {
		return nil, ErrInvalidSignature
	}
	rawPayload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, ErrMalformedToken
	}
	var p Payload
	if err := json.Unmarshal(rawPayload, &p); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMalformedToken, err)
	}
	if p.GracePeriodDays < 0 {
		p.GracePeriodDays = 0
	}
	return &p, nil
}

// EvaluateStatus enforces expiry, grace period, and OS clock rollback detection.
func EvaluateStatus(p Payload, now, lastVerifiedAt time.Time) (string, error) {
	if !lastVerifiedAt.IsZero() && now.Add(5*time.Minute).Before(lastVerifiedAt) {
		return StatusReadOnlyExpired, ErrClockRollback
	}
	if !now.After(p.ExpiresAt) {
		return StatusActive, nil
	}
	graceEnd := p.ExpiresAt.Add(time.Duration(p.GracePeriodDays) * 24 * time.Hour)
	if !now.After(graceEnd) {
		return StatusGracePeriod, nil
	}
	return StatusReadOnlyExpired, nil
}

// CheckSeatCapacity ensures activating/creating a user stays within max_active_users.
func CheckSeatCapacity(p Payload, currentActiveUsers int) error {
	if p.MaxActiveUsers > 0 && currentActiveUsers >= p.MaxActiveUsers {
		return fmt.Errorf("%w (%d/%d)", ErrSeatLimitReached, currentActiveUsers, p.MaxActiveUsers)
	}
	return nil
}
