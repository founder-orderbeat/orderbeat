package auth

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/smtp"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/config"
	"github.com/orderbeat/backend-api/backend/internal/platformcfg"
	"github.com/orderbeat/backend-api/backend/internal/secrets"
	"github.com/orderbeat/backend-api/backend/internal/db"
)

var (
	ErrUnauthorized   = errors.New("unauthorized")
	ErrForbidden      = errors.New("forbidden")
	ErrWALPendingWarn = errors.New("unsynced wal items exist; pass force=true to confirm logout")
	ErrTooManyOTP     = errors.New("too many OTP attempts for this number; please wait 15 minutes")
)

// OTP abuse limits, counted per phone/email across all challenges so that
// requesting a fresh OTP does not reset the failed-attempt count.
const (
	otpMaxRequestsPerWindow = 5
	otpMaxFailuresPerWindow = 10
	otpWindow               = 15 * time.Minute
)

type Claims struct {
	UserID           string `json:"user_id"`
	CompanyID        string `json:"company_id"`
	Role             string `json:"role"`
	CanManageSync    bool   `json:"can_manage_sync"`
	SessionID        string `json:"session_id"`
	DeviceID         string `json:"device_id"`
	SupportRequestID string `json:"support_request_id,omitempty"`
	jwt.RegisteredClaims
}

type SMSProvider interface {
	SendOTP(ctx context.Context, phoneE164, code string) error
}

type WebhookSMSProvider struct {
	WebhookURL string
	Client     *http.Client
}

func (w *WebhookSMSProvider) SendOTP(ctx context.Context, phoneE164, code string) error {
	if strings.TrimSpace(w.WebhookURL) == "" {
		return nil
	}
	raw, _ := json.Marshal(map[string]string{"phone_e164": phoneE164, "otp_code": code})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.WebhookURL, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("sms webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}

type Service struct {
	Store   *db.Store
	Cfg     config.Config
	Secrets *secrets.Box // decrypts stored provider credentials

	smsMu sync.RWMutex
	sms   SMSProvider
}

// SetSMS swaps the live SMS provider; safe while requests are running.
func (s *Service) SetSMS(p SMSProvider) {
	s.smsMu.Lock()
	s.sms = p
	s.smsMu.Unlock()
}

func (s *Service) smsProvider() SMSProvider {
	s.smsMu.RLock()
	defer s.smsMu.RUnlock()
	return s.sms
}

func NewService(store *db.Store, cfg config.Config) *Service {
	var sms SMSProvider
	if cfg.SMSWebhookURL != "" {
		sms = &WebhookSMSProvider{WebhookURL: cfg.SMSWebhookURL, Client: &http.Client{Timeout: 5 * time.Second}}
	}
	return &Service{Store: store, Cfg: cfg, sms: sms}
}

// hashOTP keys the hash with the server secret, so a leaked otp_challenges table
// cannot be brute-forced offline (there are only 900,000 possible codes).
func (s *Service) hashOTP(phone, code string) string {
	mac := hmac.New(sha256.New, []byte(s.Cfg.JWTSecret))
	mac.Write([]byte(strings.TrimSpace(phone) + ":" + strings.TrimSpace(code)))
	return hex.EncodeToString(mac.Sum(nil))
}

func generate6DigitOTP() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()+100000), nil
}

type OTPRequestResult struct {
	ChallengeID string    `json:"challenge_id"`
	ExpiresAt   time.Time `json:"expires_at"`
	DevHintCode string    `json:"dev_hint_code,omitempty"`
}

type runtimeSMSConfig struct {
	SMSProvider   string `json:"sms_provider"`
	SMSWebhookURL string `json:"sms_webhook_url"`
	SMSSenderID   string `json:"sms_sender_id"`
	SMSAPIKey     string `json:"sms_api_key"`
	EmailProvider string `json:"email_provider"`
	EmailFrom     string `json:"email_from"`
	EmailSMTPHost string `json:"email_smtp_host"`
	EmailSMTPPort string `json:"email_smtp_port"`
	EmailAPIKey   string `json:"email_api_key"`
}

func (s *Service) loadRuntimeSMSConfig(ctx context.Context) runtimeSMSConfig {
	out := runtimeSMSConfig{
		SMSProvider:   "dev_console",
		SMSWebhookURL: s.Cfg.SMSWebhookURL,
	}
	if out.SMSWebhookURL != "" {
		out.SMSProvider = "webhook"
	}
	if s.Secrets == nil {
		return out
	}
	var stored runtimeSMSConfig
	if err := platformcfg.LoadIntegrations(ctx, s.Store, s.Secrets, &stored); err != nil {
		slog.Error("load SMS/email integrations", "error", err)
		return out
	}
	if stored.SMSProvider != "" {
		out.SMSProvider = strings.ToLower(strings.TrimSpace(stored.SMSProvider))
	}
	if stored.SMSWebhookURL != "" {
		out.SMSWebhookURL = strings.TrimSpace(stored.SMSWebhookURL)
	}
	out.SMSSenderID = strings.TrimSpace(stored.SMSSenderID)
	out.SMSAPIKey = strings.TrimSpace(stored.SMSAPIKey)
	if stored.EmailProvider != "" {
		out.EmailProvider = strings.ToLower(strings.TrimSpace(stored.EmailProvider))
	}
	out.EmailFrom = strings.TrimSpace(stored.EmailFrom)
	out.EmailSMTPHost = strings.TrimSpace(stored.EmailSMTPHost)
	out.EmailSMTPPort = strings.TrimSpace(stored.EmailSMTPPort)
	out.EmailAPIKey = strings.TrimSpace(stored.EmailAPIKey)
	return out
}

func (s *Service) deliverViaConfiguredEmail(ctx context.Context, cfg runtimeSMSConfig, toEmail, code string) error {
	from := cfg.EmailFrom
	if from == "" {
		from = "noreply@orderbeat.in"
	}
	client := &http.Client{Timeout: 8 * time.Second}
	switch cfg.EmailProvider {
	case "resend":
		if cfg.EmailAPIKey == "" {
			return errors.New("Resend email_api_key not configured in Admin -> Integrations")
		}
		payload, _ := json.Marshal(map[string]any{
			"from":    from,
			"to":      []string{toEmail},
			"subject": "Your OrderBeat Login OTP: " + code,
			"text":    fmt.Sprintf("Your OrderBeat login OTP is %s. Valid for 10 minutes.", code),
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.resend.com/emails", bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+cfg.EmailAPIKey)
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			var errResp struct {
				Message string `json:"message"`
			}
			_ = json.Unmarshal(body, &errResp)
			if errResp.Message != "" {
				return fmt.Errorf("Resend returned HTTP %d: %s", resp.StatusCode, errResp.Message)
			}
			return fmt.Errorf("Resend returned HTTP %d", resp.StatusCode)
		}
		return nil
	case "smtp":
		if cfg.EmailSMTPHost == "" || cfg.EmailAPIKey == "" {
			return errors.New("SMTP host and password/app-key required in Admin -> Integrations")
		}
		port := cfg.EmailSMTPPort
		if port == "" {
			port = "587"
		}
		smtpUser := from
		if parts := strings.SplitN(cfg.EmailAPIKey, ":", 2); len(parts) == 2 && strings.Contains(parts[0], "@") {
			smtpUser = parts[0]
			cfg.EmailAPIKey = parts[1]
		}
		msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: Your OrderBeat Login OTP: %s\r\n\r\nYour OrderBeat login OTP is %s. Valid for 10 minutes.\r\n", from, toEmail, code, code)
		auth := smtp.PlainAuth("", smtpUser, cfg.EmailAPIKey, cfg.EmailSMTPHost)
		return smtp.SendMail(cfg.EmailSMTPHost+":"+port, auth, from, []string{toEmail}, []byte(msg))
	default:
		return errors.New("Email OTP provider not configured in Admin -> Integrations (select Resend or SMTP)")
	}
}

func (s *Service) deliverViaConfiguredSMS(ctx context.Context, cfg runtimeSMSConfig, phone, code string) error {
	client := &http.Client{Timeout: 6 * time.Second}
	switch cfg.SMSProvider {
	case "webhook":
		if cfg.SMSWebhookURL == "" {
			return nil
		}
		return (&WebhookSMSProvider{WebhookURL: cfg.SMSWebhookURL, Client: client}).SendOTP(ctx, phone, code)
	case "msg91":
		if cfg.SMSAPIKey == "" {
			return errors.New("MSG91 sms_api_key not configured in Admin -> Integrations")
		}
		digits := strings.TrimPrefix(strings.ReplaceAll(strings.ReplaceAll(phone, "-", ""), " ", ""), "+")
		endpoint := cfg.SMSWebhookURL
		if endpoint == "" {
			endpoint = "https://control.msg91.com/api/v5/otp"
		}
		payload, _ := json.Marshal(map[string]any{
			"mobile":   digits,
			"otp":      code,
			"sender":   cfg.SMSSenderID,
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("authkey", cfg.SMSAPIKey)
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			return fmt.Errorf("MSG91 returned HTTP %d", resp.StatusCode)
		}
		return nil
	case "fast2sms":
		if cfg.SMSAPIKey == "" {
			return errors.New("Fast2SMS sms_api_key not configured in Admin -> Integrations")
		}
		digits := strings.TrimPrefix(strings.ReplaceAll(strings.ReplaceAll(phone, "-", ""), " ", ""), "+91")
		digits = strings.TrimPrefix(digits, "+")
		payload, _ := json.Marshal(map[string]any{
			"route":            "otp",
			"variables_values": code,
			"numbers":          digits,
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://www.fast2sms.com/dev/bulkV2", bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("authorization", cfg.SMSAPIKey)
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			return fmt.Errorf("Fast2SMS returned HTTP %d", resp.StatusCode)
		}
		return nil
	case "twilio":
		parts := strings.SplitN(cfg.SMSAPIKey, ":", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" || cfg.SMSSenderID == "" {
			return errors.New("Twilio requires sms_api_key as SID:AuthToken and sms_sender_id as From number")
		}
		form := url.Values{}
		form.Set("To", phone)
		form.Set("From", cfg.SMSSenderID)
		form.Set("Body", fmt.Sprintf("Your OrderBeat login OTP is %s. Valid for 10 minutes.", code))
		endpoint := fmt.Sprintf("https://api.twilio.com/2010-04-01/Accounts/%s/Messages.json", parts[0])
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.SetBasicAuth(parts[0], parts[1])
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			return fmt.Errorf("Twilio returned HTTP %d", resp.StatusCode)
		}
		return nil
	default:
		return nil
	}
}

func (s *Service) RequestOTP(ctx context.Context, phone string) (*OTPRequestResult, error) {
	phone = strings.TrimSpace(phone)
	if phone == "" {
		return nil, errors.New("phone_e164 or email is required")
	}
	isEmail := strings.Contains(phone, "@")
	if isEmail {
		phone = strings.ToLower(phone)
	}
	if strings.HasPrefix(phone, DemoPhonePrefix) {
		return nil, errors.New("this is a demo account: open the sandbox page and pick a demo user to sign in")
	}
	smsCfg := s.loadRuntimeSMSConfig(ctx)
	// The fixed dev OTP and the hint in the response exist only in explicit dev mode.
	// There is deliberately no production override (previously super-admins could get one).
	allowDummy := s.Cfg.IsDev()

	code := s.Cfg.DevOTPBypass
	if !allowDummy || code == "" {
		var err error
		code, err = generate6DigitOTP()
		if err != nil {
			return nil, err
		}
	}
	var recent int
	if err := s.Store.Pool.QueryRow(ctx, `
		SELECT count(*) FROM otp_challenges WHERE phone_e164 = $1 AND created_at > NOW() - make_interval(secs => $2)
	`, phone, otpWindow.Seconds()).Scan(&recent); err != nil {
		return nil, fmt.Errorf("check otp rate: %w", err)
	}
	// Local dev and the integration tests sign in many times a minute with the dev code.
	if recent >= otpMaxRequestsPerWindow && !s.Cfg.IsDev() {
		return nil, ErrTooManyOTP
	}
	challengeID := uuid.NewString()
	expiresAt := time.Now().UTC().Add(10 * time.Minute)
	_, err := s.Store.Pool.Exec(ctx, `
		INSERT INTO otp_challenges (id, phone_e164, otp_hash, purpose, expires_at)
		VALUES ($1, $2, $3, 'LOGIN', $4)
	`, challengeID, phone, s.hashOTP(phone, code), expiresAt)
	if err != nil {
		return nil, fmt.Errorf("create otp challenge: %w", err)
	}
	if isEmail {
		if smsCfg.EmailProvider != "" && smsCfg.EmailProvider != "disabled" {
			if err := s.deliverViaConfiguredEmail(ctx, smsCfg, phone, code); err != nil {
				return nil, fmt.Errorf("deliver email otp: %w", err)
			}
		} else if !allowDummy {
			return nil, errors.New("Email OTP not configured in Admin -> Integrations")
		}
	} else if sms := s.smsProvider(); sms != nil {
		if err := sms.SendOTP(ctx, phone, code); err != nil {
			return nil, fmt.Errorf("deliver otp: %w", err)
		}
	} else if smsCfg.SMSProvider != "dev_console" {
		if err := s.deliverViaConfiguredSMS(ctx, smsCfg, phone, code); err != nil {
			return nil, fmt.Errorf("deliver otp: %w", err)
		}
	} else if !allowDummy {
		return nil, errors.New("SMS OTP provider not configured; contact Super Admin or use Email login")
	}
	res := &OTPRequestResult{
		ChallengeID: challengeID,
		ExpiresAt:   expiresAt,
	}
	if allowDummy {
		res.DevHintCode = code
	}
	return res, nil
}

type VerifyOTPInput struct {
	CompanyID         string `json:"company_id"`
	WorkspaceCode     string `json:"workspace_code"`
	PhoneE164         string `json:"phone_e164"`
	OTPCode           string `json:"otp_code"`
	DeviceFingerprint string `json:"device_fingerprint"`
	DeviceLabel       string `json:"device_label"`
}

type LoginResponse struct {
	AccessToken   string `json:"access_token"`
	RefreshToken  string `json:"refresh_token"`
	TokenType     string `json:"token_type"`
	ExpiresInSec  int    `json:"expires_in_sec"`
	SessionID     string `json:"session_id"`
	DeviceID      string `json:"device_id"`
	CompanyID     string `json:"company_id"`
	UserID        string `json:"user_id"`
	FullName      string `json:"full_name"`
	Role          string `json:"role"`
	CanManageSync bool   `json:"can_manage_sync"`
}

func (s *Service) VerifyOTPAndBind(ctx context.Context, in VerifyOTPInput) (*LoginResponse, error) {
	in.PhoneE164 = strings.TrimSpace(in.PhoneE164)
	if strings.Contains(in.PhoneE164, "@") {
		in.PhoneE164 = strings.ToLower(in.PhoneE164)
	}
	in.OTPCode = strings.TrimSpace(in.OTPCode)
	in.DeviceFingerprint = strings.TrimSpace(in.DeviceFingerprint)
	if in.DeviceFingerprint == "" {
		in.DeviceFingerprint = "web-browser-default"
	}
	if in.DeviceLabel == "" {
		in.DeviceLabel = "Bound Device"
	}

	// Resolve company_id from workspace_code if company_id wasn't supplied directly.
	companyID := strings.TrimSpace(in.CompanyID)
	if companyID == "" && strings.TrimSpace(in.WorkspaceCode) != "" {
		err := s.Store.Pool.QueryRow(ctx, `
			SELECT id::text FROM companies WHERE UPPER(workspace_code) = UPPER($1)
		`, strings.TrimSpace(in.WorkspaceCode)).Scan(&companyID)
		if err != nil {
			return nil, fmt.Errorf("%w: unknown workspace_code", ErrUnauthorized)
		}
	}
	if companyID == "" {
		return nil, fmt.Errorf("%w: company_id or workspace_code is required", ErrUnauthorized)
	}

	// Validate OTP challenge with attempt lockout (or dev bypass code in dev environment).
	if !(s.Cfg.IsDev() && in.OTPCode == s.Cfg.DevOTPBypass) {
		var chID, storedHash string
		var attempts int
		err := s.Store.Pool.QueryRow(ctx, `
			SELECT id::text, otp_hash, attempts
			FROM otp_challenges
			WHERE phone_e164 = $1
			  AND consumed_at IS NULL
			  AND expires_at > NOW()
			ORDER BY created_at DESC
			LIMIT 1
		`, in.PhoneE164).Scan(&chID, &storedHash, &attempts)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid or expired otp", ErrUnauthorized)
		}
		if attempts >= 5 {
			return nil, fmt.Errorf("%w: otp locked after 5 failed attempts", ErrForbidden)
		}
		var recentFailures int
		if err := s.Store.Pool.QueryRow(ctx, `
			SELECT COALESCE(SUM(attempts), 0) FROM otp_challenges
			WHERE phone_e164 = $1 AND created_at > NOW() - make_interval(secs => $2)
		`, in.PhoneE164, otpWindow.Seconds()).Scan(&recentFailures); err != nil {
			return nil, fmt.Errorf("check otp failures: %w", err)
		}
		if recentFailures >= otpMaxFailuresPerWindow {
			return nil, ErrTooManyOTP
		}
		if !hmac.Equal([]byte(storedHash), []byte(s.hashOTP(in.PhoneE164, in.OTPCode))) {
			_, _ = s.Store.Pool.Exec(ctx, `UPDATE otp_challenges SET attempts = attempts + 1 WHERE id = $1`, chID)
			return nil, fmt.Errorf("%w: invalid otp code", ErrUnauthorized)
		}
		_, _ = s.Store.Pool.Exec(ctx, `UPDATE otp_challenges SET consumed_at = NOW() WHERE id = $1`, chID)
	}

	var out LoginResponse
	err := s.Store.WithTenantTx(ctx, companyID, func(tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(ctx, `
			SELECT id::text, full_name, role, can_manage_sync, status
			FROM users
			WHERE company_id = $1
			  AND (phone_e164 = $2 OR (email IS NOT NULL AND LOWER(email) = LOWER($2)))
		`, companyID, in.PhoneE164).Scan(&out.UserID, &out.FullName, &out.Role, &out.CanManageSync, &status)
		if err != nil {
			return fmt.Errorf("%w: user not found in company", ErrUnauthorized)
		}
		if status != "ACTIVE" {
			return fmt.Errorf("%w: user status is %s", ErrForbidden, status)
		}

		return s.issueSession(ctx, tx, companyID, &out, in.DeviceFingerprint, in.DeviceLabel, "OTP")
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// DemoPhonePrefix marks the placeholder numbers of the demo workspace's
// users. No SMS is ever sent to them: they sign in through DemoLogin.
const DemoPhonePrefix = "+91-00000-"

// DemoLogin signs a user of the demo workspace in without an SMS code. It
// works only for a company marked is_demo, so no real tenant can be entered
// this way.
func (s *Service) DemoLogin(ctx context.Context, companyID, userID, fingerprint, label string) (*LoginResponse, error) {
	var isDemo bool
	if err := s.Store.Pool.QueryRow(ctx, `SELECT is_demo FROM companies WHERE id = $1`, companyID).Scan(&isDemo); err != nil || !isDemo {
		return nil, fmt.Errorf("%w: demo is not available", ErrForbidden)
	}
	fingerprint = strings.TrimSpace(fingerprint)
	if fingerprint == "" {
		fingerprint = "demo-browser"
	}
	if label == "" {
		label = "Demo browser"
	}
	var out LoginResponse
	err := s.Store.WithTenantTx(ctx, companyID, func(tx pgx.Tx) error {
		var status string
		if err := tx.QueryRow(ctx, `
			SELECT id::text, full_name, role, can_manage_sync, status
			FROM users WHERE company_id = $1 AND id = $2
		`, companyID, userID).Scan(&out.UserID, &out.FullName, &out.Role, &out.CanManageSync, &status); err != nil {
			return fmt.Errorf("%w: user not found in demo", ErrUnauthorized)
		}
		if status != "ACTIVE" {
			return fmt.Errorf("%w: user status is %s", ErrForbidden, status)
		}
		return s.issueSession(ctx, tx, companyID, &out, fingerprint, label, "DEMO")
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// MintSupportSessionToken issues a time-boxed scoped JWT for an approved PLATFORM_SUPPORT session.
func (s *Service) MintSupportSessionToken(targetCompanyID, supportUserID, role, supportRequestID string, ttl time.Duration) (string, int, error) {
	if ttl <= 0 || ttl > 24*time.Hour {
		ttl = 2 * time.Hour
	}
	now := time.Now().UTC()
	claims := Claims{
		UserID:           supportUserID,
		CompanyID:        targetCompanyID,
		Role:             role,
		CanManageSync:    true,
		SessionID:        uuid.NewString(),
		DeviceID:         "platform-support",
		SupportRequestID: supportRequestID,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.NewString(),
			Subject:   supportUserID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString([]byte(s.Cfg.JWTSecret))
	if err != nil {
		return "", 0, err
	}
	return signed, int(ttl.Seconds()), nil
}

func (s *Service) mintTokens(userID, companyID, role string, canSync bool, sessionID, deviceID, tokenJTI, refreshJTI string, refreshExp time.Time) (string, string, int, error) {
	expiresIn := 12 * time.Hour
	claims := Claims{
		UserID:        userID,
		CompanyID:     companyID,
		Role:          role,
		CanManageSync: canSync,
		SessionID:     sessionID,
		DeviceID:      deviceID,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        tokenJTI,
			Subject:   userID,
			IssuedAt:  jwt.NewNumericDate(time.Now().UTC()),
			ExpiresAt: jwt.NewNumericDate(time.Now().UTC().Add(expiresIn)),
		},
	}
	accessStr, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(s.Cfg.JWTSecret))
	if err != nil {
		return "", "", 0, fmt.Errorf("sign access jwt: %w", err)
	}
	refClaims := Claims{
		UserID:    userID,
		CompanyID: companyID,
		SessionID: sessionID,
		DeviceID:  deviceID,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        refreshJTI,
			Subject:   userID,
			IssuedAt:  jwt.NewNumericDate(time.Now().UTC()),
			ExpiresAt: jwt.NewNumericDate(refreshExp),
		},
	}
	refreshStr, err := jwt.NewWithClaims(jwt.SigningMethodHS256, refClaims).SignedString([]byte(s.Cfg.JWTSecret))
	if err != nil {
		return "", "", 0, fmt.Errorf("sign refresh jwt: %w", err)
	}
	return accessStr, refreshStr, int(expiresIn.Seconds()), nil
}

func (s *Service) RefreshSession(ctx context.Context, refreshToken string) (*LoginResponse, error) {
	var claims Claims
	parsed, err := jwt.ParseWithClaims(strings.TrimSpace(refreshToken), &claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, ErrUnauthorized
		}
		return []byte(s.Cfg.JWTSecret), nil
	})
	if err != nil || !parsed.Valid || claims.CompanyID == "" || claims.SessionID == "" {
		return nil, ErrUnauthorized
	}

	var out LoginResponse
	err = s.Store.WithTenantTx(ctx, claims.CompanyID, func(tx pgx.Tx) error {
		var sessState, userStatus, devStatus string
		var dbRefJTI string
		var refExp time.Time
		if err := tx.QueryRow(ctx, `
			SELECT us.state, COALESCE(us.refresh_token_jti::text,''), COALESCE(us.refresh_expires_at, NOW() - INTERVAL '1 day'),
			       u.full_name, u.role, u.can_manage_sync, u.status,
			       COALESCE(ud.status, 'ACTIVE')
			FROM user_sessions us
			JOIN users u ON u.id = us.user_id
			LEFT JOIN user_devices ud ON ud.id = us.device_id
			WHERE us.id = $1
		`, claims.SessionID).Scan(&sessState, &dbRefJTI, &refExp, &out.FullName, &out.Role, &out.CanManageSync, &userStatus, &devStatus); err != nil {
			return ErrUnauthorized
		}
		if sessState != "LOGGED_IN" || dbRefJTI != claims.ID || time.Now().UTC().After(refExp) || userStatus != "ACTIVE" || devStatus != "ACTIVE" {
			return ErrUnauthorized
		}

		newAccessJTI := uuid.NewString()
		newRefreshJTI := uuid.NewString()
		newRefreshExp := time.Now().UTC().Add(30 * 24 * time.Hour)
		_, err := tx.Exec(ctx, `
			UPDATE user_sessions
			SET token_jti = $2, refresh_token_jti = $3, refresh_expires_at = $4
			WHERE id = $1
		`, claims.SessionID, newAccessJTI, newRefreshJTI, newRefreshExp)
		if err != nil {
			return err
		}
		aTok, rTok, expSec, err := s.mintTokens(claims.UserID, claims.CompanyID, out.Role, out.CanManageSync, claims.SessionID, claims.DeviceID, newAccessJTI, newRefreshJTI, newRefreshExp)
		if err != nil {
			return err
		}
		out.AccessToken = aTok
		out.RefreshToken = rTok
		out.TokenType = "Bearer"
		out.ExpiresInSec = expSec
		out.SessionID = claims.SessionID
		out.DeviceID = claims.DeviceID
		out.CompanyID = claims.CompanyID
		out.UserID = claims.UserID
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// AuthenticateRequest parses the Bearer JWT and verifies session, user, and bound device are all ACTIVE under RLS.
func (s *Service) AuthenticateRequest(r *http.Request) (*Claims, error) {
	raw := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(raw, "Bearer ") {
		return nil, ErrUnauthorized
	}
	tokenStr := strings.TrimSpace(strings.TrimPrefix(raw, "Bearer "))
	var claims Claims
	parsed, err := jwt.ParseWithClaims(tokenStr, &claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, ErrUnauthorized
		}
		return []byte(s.Cfg.JWTSecret), nil
	})
	if err != nil || !parsed.Valid {
		return nil, ErrUnauthorized
	}

	// Role and sync permission are read fresh on every request, so a demotion or a
	// revoked sync delegation takes effect immediately instead of when the token expires.
	var sessionState, userStatus, devStatus, role string
	var canSync bool
	err = s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), `
			SELECT us.state, u.status, COALESCE(ud.status, 'ACTIVE'), u.role, u.can_manage_sync
			FROM user_sessions us
			JOIN users u ON u.id = us.user_id
			LEFT JOIN user_devices ud ON ud.id = us.device_id
			WHERE us.id = $1 AND us.token_jti = $2
		`, claims.SessionID, claims.ID).Scan(&sessionState, &userStatus, &devStatus, &role, &canSync)
	})
	if err != nil || sessionState != "LOGGED_IN" || userStatus != "ACTIVE" || devStatus != "ACTIVE" {
		return nil, ErrUnauthorized
	}
	// Support sessions keep the scoped role they were granted; normal sessions use the live role.
	if claims.SupportRequestID == "" {
		claims.Role = role
		claims.CanManageSync = canSync
	}
	return &claims, nil
}

// Logout revokes the active session, enforcing the WAL guard unless Force is true.
func (s *Service) Logout(ctx context.Context, claims *Claims, pendingWAL int, force bool) error {
	if pendingWAL > 0 && !force {
		_ = s.Store.WithTenantTx(ctx, claims.CompanyID, func(tx pgx.Tx) error {
			_, _ = tx.Exec(ctx, `
				INSERT INTO auth_login_logs (company_id, user_id, device_id, session_id, action, pending_wal_count, detail)
				VALUES ($1, $2, $3, $4, 'LOGOUT_WARNED_WAL', $5, 'Blocked logout due to pending local WAL items')
			`, claims.CompanyID, claims.UserID, claims.DeviceID, claims.SessionID, pendingWAL)
			return nil
		})
		return fmt.Errorf("%w (%d pending)", ErrWALPendingWarn, pendingWAL)
	}

	return s.Store.WithTenantTx(ctx, claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE user_sessions
			SET state = 'LOGGED_OUT', pending_wal_on_logout = $2, logged_out_at = NOW()
			WHERE id = $1
		`, claims.SessionID, pendingWAL)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE field_shifts
			SET status = 'SHIFT_ENDED', ended_at = NOW()
			WHERE company_id = $1 AND user_id = $2 AND status = 'SHIFT_ACTIVE'
		`, claims.CompanyID, claims.UserID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO auth_login_logs (company_id, user_id, device_id, session_id, action, pending_wal_count, detail)
			VALUES ($1, $2, $3, $4, 'LOGOUT_EXPLICIT', $5, 'Session revoked & open shift closed')
		`, claims.CompanyID, claims.UserID, claims.DeviceID, claims.SessionID, pendingWAL)
		if err != nil {
			return err
		}
		return db.LogAudit(ctx, tx, claims.CompanyID, claims.UserID, "LOGOUT_EXPLICIT", "USER_SESSION", claims.SessionID, map[string]any{
			"pending_wal_on_logout": pendingWAL,
			"forced":                force,
		})
	})
}

// issueSession binds the device, opens a session and mints tokens for a user that
// has already been authenticated (by OTP or passkey). out must carry UserID,
// Role and CanManageSync; it is completed in place.
func (s *Service) issueSession(ctx context.Context, tx pgx.Tx, companyID string, out *LoginResponse, fingerprint, label, method string) error {
	// Upsert bound device inside tenant RLS context.
	var devStatus string
	err := tx.QueryRow(ctx, `
		INSERT INTO user_devices (user_id, company_id, device_fingerprint, device_label, status, last_seen_at)
		VALUES ($1, $2, $3, $4, 'ACTIVE', NOW())
		ON CONFLICT (user_id, device_fingerprint)
		DO UPDATE SET last_seen_at = NOW(), device_label = EXCLUDED.device_label
		RETURNING id::text, status
	`, out.UserID, companyID, fingerprint, label).Scan(&out.DeviceID, &devStatus)
	if err != nil {
		return fmt.Errorf("bind device: %w", err)
	}
	if devStatus != "ACTIVE" {
		return fmt.Errorf("%w: device is %s", ErrForbidden, devStatus)
	}

	out.SessionID = uuid.NewString()
	tokenJTI := uuid.NewString()
	refreshJTI := uuid.NewString()
	refreshExp := time.Now().UTC().Add(30 * 24 * time.Hour)
	_, err = tx.Exec(ctx, `
		INSERT INTO user_sessions (id, company_id, user_id, device_id, token_jti, refresh_token_jti, refresh_expires_at, state)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 'LOGGED_IN')
	`, out.SessionID, companyID, out.UserID, out.DeviceID, tokenJTI, refreshJTI, refreshExp)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO auth_login_logs (company_id, user_id, device_id, session_id, action, detail)
		VALUES ($1, $2, $3, $4, 'LOGIN_SUCCESS', $5)
	`, companyID, out.UserID, out.DeviceID, out.SessionID, "Verified ACTIVE user via "+method+" & bound device "+label)
	if err != nil {
		return fmt.Errorf("log auth event: %w", err)
	}

	if err := db.LogAudit(ctx, tx, companyID, out.UserID, "LOGIN_SUCCESS", "USER_SESSION", out.SessionID, map[string]any{
		"device_id":          out.DeviceID,
		"device_fingerprint": fingerprint,
		"method":             method,
	}); err != nil {
		return err
	}

	signed, refreshSigned, expiresInSec, err := s.mintTokens(out.UserID, companyID, out.Role, out.CanManageSync, out.SessionID, out.DeviceID, tokenJTI, refreshJTI, refreshExp)
	if err != nil {
		return err
	}
	out.AccessToken = signed
	out.RefreshToken = refreshSigned
	out.TokenType = "Bearer"
	out.ExpiresInSec = expiresInSec
	out.CompanyID = companyID
	return nil
}
