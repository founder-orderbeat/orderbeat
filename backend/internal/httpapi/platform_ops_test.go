package httpapi

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/ai"
)

func TestComputeMargin(t *testing.T) {
	rev, cost, margin, pct := computeMargin(1000, 500, 200, 100, 0)
	if rev != 1500 || cost != 300 || margin != 1200 || pct != 80 {
		t.Fatalf("got rev=%v cost=%v margin=%v pct=%v", rev, cost, margin, pct)
	}
	if _, _, _, pct := computeMargin(0, 0, 10, 0, 0); pct != 0 {
		t.Fatalf("zero revenue should give 0%% margin, got %v", pct)
	}
}

func TestInCanaryIsDeterministicAndBounded(t *testing.T) {
	if inCanary("c1", "1.0.0", 0) || !inCanary("c1", "1.0.0", 100) {
		t.Fatal("0% must exclude and 100% must include")
	}
	if inCanary("c1", "1.0.0", 37) != inCanary("c1", "1.0.0", 37) {
		t.Fatal("canary placement must be deterministic")
	}
	in := 0
	for i := 0; i < 1000; i++ {
		if inCanary(string(rune('a'+i%26))+string(rune(i)), "2.0.0", 25) {
			in++
		}
	}
	if in < 150 || in > 350 {
		t.Fatalf("25%% canary placed %d/1000 tenants", in)
	}
}

func TestSelectTCPBuildForTenant(t *testing.T) {
	builds := []tcpBuildDTO{
		{ID: "b3", Version: "3.0.0", Channel: "BETA"},
		{ID: "b2", Version: "2.0.0", Channel: "STABLE", RolloutPercent: 0},
		{ID: "b1", Version: "1.0.0", Channel: "STABLE", RolloutPercent: 100},
		{ID: "b0", Version: "0.9.0", Channel: "REVOKED", RolloutPercent: 100},
	}
	if b := selectTCPBuildForTenant("c1", "LOCKED", builds); b != nil {
		t.Fatalf("LOCKED tenants get no OTA, got %s", b.ID)
	}
	if b := selectTCPBuildForTenant("c1", "BETA", builds); b == nil || b.ID != "b3" {
		t.Fatalf("BETA tenant should get newest beta build, got %+v", b)
	}
	if b := selectTCPBuildForTenant("c1", "STABLE", builds); b == nil || b.ID != "b1" {
		t.Fatalf("STABLE tenant outside 0%% canary should stay on b1, got %+v", b)
	}
}

func TestTCPSignatureVerifies(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	sum := sha256.Sum256([]byte("tdl-bytes"))
	msg := tcpSigningMessage("1.2.3", hex.EncodeToString(sum[:]))
	if !ed25519.Verify(pub, msg, ed25519.Sign(priv, msg)) {
		t.Fatal("signature over signing message must verify")
	}
}

func superAdminToken(t *testing.T, h http.Handler) string {
	t.Helper()
	_ = doReq(t, h, http.MethodPost, "/v1/auth/otp/request", "", map[string]string{
		"workspace_code": "QS-PLATFORM", "phone_e164": "+91-90000-00001",
	})
	rec := doReq(t, h, http.MethodPost, "/v1/auth/otp/verify", "", map[string]string{
		"workspace_code": "QS-PLATFORM", "phone_e164": "+91-90000-00001", "otp_code": "849201",
		"device_fingerprint": "platform-ops-" + uuid.NewString()[:6], "device_label": "Platform Ops Test",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("super-admin login failed: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out.AccessToken
}

func TestPlatformBillingPaymentsFlagsAndTCPOTA(t *testing.T) {
	srv, _ := setupTestServer(t)
	h := srv.Handler()
	const coID = "00000000-0000-0000-0000-000000000001"
	adminTok := loginUser(t, h, "ACME26", "+91-98450-44003")
	saTok := superAdminToken(t, h)

	// Tenant admin cannot reach platform endpoints.
	for _, path := range []string{"/v1/super-admin/usage", "/v1/super-admin/payments", "/v1/super-admin/feature-flags", "/v1/super-admin/tcp-builds", "/v1/super-admin/pricing"} {
		if rec := doReq(t, h, http.MethodGet, path, adminTok, nil); rec.Code != http.StatusForbidden {
			t.Fatalf("%s should be forbidden for tenant admin, got %d", path, rec.Code)
		}
	}

	// Per-user AI cap: set and read back.
	var users struct {
		Items []struct {
			ID   string `json:"id"`
			Role string `json:"role"`
			Cap  *int   `json:"ai_daily_credit_cap"`
		} `json:"items"`
	}
	_ = json.Unmarshal(doReq(t, h, http.MethodGet, "/v1/admin/users", adminTok, nil).Body.Bytes(), &users)
	var repID string
	for _, u := range users.Items {
		if u.Role == "FIELD_REP" {
			repID = u.ID
			break
		}
	}
	if repID == "" {
		t.Fatal("seed has no FIELD_REP user")
	}
	if rec := doReq(t, h, http.MethodPatch, "/v1/admin/users/"+repID, adminTok, map[string]any{"ai_daily_credit_cap": 40}); rec.Code != http.StatusOK {
		t.Fatalf("set ai cap failed: %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(doReq(t, h, http.MethodGet, "/v1/admin/users", adminTok, nil).Body.Bytes(), &users)
	for _, u := range users.Items {
		if u.ID == repID && (u.Cap == nil || *u.Cap != 40) {
			t.Fatalf("ai cap not persisted: %+v", u)
		}
	}
	t.Cleanup(func() {
		_ = doReq(t, h, http.MethodPatch, "/v1/admin/users/"+repID, adminTok, map[string]any{"clear_ai_daily_credit_cap": true})
	})

	// A 0-credit daily cap stops the admin's own model use. (Reading a message by
	// rules alone costs nothing, so the cap does not apply to it.)
	var adminID string
	var phoned struct {
		Items []struct {
			ID    string `json:"id"`
			Phone string `json:"phone_e164"`
		} `json:"items"`
	}
	_ = json.Unmarshal(doReq(t, h, http.MethodGet, "/v1/admin/users", adminTok, nil).Body.Bytes(), &phoned)
	for _, u := range phoned.Items {
		if u.Phone == "+91-98450-44003" {
			adminID = u.ID
		}
	}
	if rec := doReq(t, h, http.MethodPatch, "/v1/admin/users/"+adminID, adminTok, map[string]any{"ai_daily_credit_cap": 0}); rec.Code != http.StatusOK {
		t.Fatalf("set own ai cap failed: %d %s", rec.Code, rec.Body.String())
	}
	capErr := srv.Store.WithTenantTx(context.Background(), "00000000-0000-0000-0000-000000000001", func(tx pgx.Tx) error {
		_, err := ai.ChargeModelUse(context.Background(), tx, "00000000-0000-0000-0000-000000000001", adminID, "AI_SHELF_PHOTO", "test-model", 2)
		return err
	})
	_ = doReq(t, h, http.MethodPatch, "/v1/admin/users/"+adminID, adminTok, map[string]any{"clear_ai_daily_credit_cap": true})
	if !errors.Is(capErr, ai.ErrUserAICapExceeded) {
		t.Fatalf("model use over the daily cap should be refused, got %v", capErr)
	}

	// Billing + NEFT pack purchase, approved by platform.
	var before struct {
		AIBalance int `json:"ai_credit_balance"`
	}
	billRec := doReq(t, h, http.MethodGet, "/v1/admin/billing", adminTok, nil)
	if billRec.Code != http.StatusOK {
		t.Fatalf("billing failed: %d %s", billRec.Code, billRec.Body.String())
	}
	_ = json.Unmarshal(billRec.Body.Bytes(), &before)
	utr := "UTR" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", ""))[:12]
	payRec := doReq(t, h, http.MethodPost, "/v1/admin/payments", adminTok, map[string]any{"purpose": "AI_PACK", "pack_code": "AI_1K", "utr_reference": utr})
	if payRec.Code != http.StatusCreated {
		t.Fatalf("submit payment failed: %d %s", payRec.Code, payRec.Body.String())
	}
	var pay struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(payRec.Body.Bytes(), &pay)
	if dup := doReq(t, h, http.MethodPost, "/v1/admin/payments", adminTok, map[string]any{"purpose": "AI_PACK", "pack_code": "AI_1K", "utr_reference": utr}); dup.Code != http.StatusBadRequest {
		t.Fatalf("duplicate UTR should be rejected, got %d", dup.Code)
	}
	pending := doReq(t, h, http.MethodGet, "/v1/super-admin/payments?status=PENDING", saTok, nil)
	if pending.Code != http.StatusOK || !strings.Contains(pending.Body.String(), pay.ID) {
		t.Fatalf("pending payments missing new UTR: %d %s", pending.Code, pending.Body.String())
	}
	rev := doReq(t, h, http.MethodPost, "/v1/super-admin/payments/"+pay.ID+"/review", saTok, map[string]any{"company_id": coID, "decision": "APPROVED"})
	if rev.Code != http.StatusOK {
		t.Fatalf("approve payment failed: %d %s", rev.Code, rev.Body.String())
	}
	if again := doReq(t, h, http.MethodPost, "/v1/super-admin/payments/"+pay.ID+"/review", saTok, map[string]any{"company_id": coID, "decision": "APPROVED"}); again.Code != http.StatusBadRequest {
		t.Fatalf("double approval should fail, got %d", again.Code)
	}
	var after struct {
		AIBalance int `json:"ai_credit_balance"`
	}
	_ = json.Unmarshal(doReq(t, h, http.MethodGet, "/v1/admin/billing", adminTok, nil).Body.Bytes(), &after)
	if after.AIBalance != before.AIBalance+1000 {
		t.Fatalf("AI balance %d -> %d, want +1000", before.AIBalance, after.AIBalance)
	}

	// Usage & margins.
	if rec := doReq(t, h, http.MethodGet, "/v1/super-admin/usage?days=30", saTok, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "gross_margin_inr") {
		t.Fatalf("usage failed: %d %s", rec.Code, rec.Body.String())
	}

	// Feature flag override.
	if rec := doReq(t, h, http.MethodPut, "/v1/super-admin/feature-flags", saTok, map[string]any{"company_id": coID, "flag_key": "gst_einvoice", "enabled": true}); rec.Code != http.StatusOK {
		t.Fatalf("flag override failed: %d %s", rec.Code, rec.Body.String())
	}
	var flags struct {
		Flags map[string]bool `json:"flags"`
	}
	_ = json.Unmarshal(doReq(t, h, http.MethodGet, "/v1/admin/feature-flags", adminTok, nil).Body.Bytes(), &flags)
	if !flags.Flags["gst_einvoice"] {
		t.Fatalf("tenant should see gst_einvoice enabled: %+v", flags.Flags)
	}
	t.Cleanup(func() {
		_ = doReq(t, h, http.MethodPut, "/v1/super-admin/feature-flags", saTok, map[string]any{"company_id": coID, "flag_key": "gst_einvoice"})
	})

	// .tcp signing + rollout.
	version := "test-" + uuid.NewString()[:8]
	artifact := []byte("[#Menu: Gateway of Tally] OrderBeat TDL " + version)
	bRec := doReq(t, h, http.MethodPost, "/v1/super-admin/tcp-builds", saTok, map[string]any{
		"version": version, "release_notes": "integration", "artifact_b64": base64.StdEncoding.EncodeToString(artifact),
	})
	if bRec.Code != http.StatusCreated {
		t.Fatalf("tcp upload failed: %d %s", bRec.Code, bRec.Body.String())
	}
	var build tcpBuildDTO
	_ = json.Unmarshal(bRec.Body.Bytes(), &build)
	t.Cleanup(func() {
		_, _ = srv.Store.Pool.Exec(context.Background(), `DELETE FROM tcp_builds WHERE id = $1`, build.ID)
	})
	sig, _ := base64.StdEncoding.DecodeString(build.SignatureB64)
	if !ed25519.Verify(srv.LicensePrivKey.Public().(ed25519.PublicKey), tcpSigningMessage(build.Version, build.SHA256Hex), sig) {
		t.Fatal("tcp build signature does not verify")
	}
	if rec := doReq(t, h, http.MethodPost, "/v1/super-admin/tcp-builds/"+build.ID+"/rollout", saTok, map[string]any{"channel": "STABLE", "rollout_percent": 10}); rec.Code != http.StatusOK {
		t.Fatalf("rollout failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(t, h, http.MethodPost, "/v1/super-admin/tcp-builds/"+build.ID+"/rollout", saTok, map[string]any{"rollout_percent": 101}); rec.Code != http.StatusBadRequest {
		t.Fatalf("rollout > 100 should fail, got %d", rec.Code)
	}
}
