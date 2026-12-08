package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/orderbeat/backend-api/backend/internal/secrets"
)

const (
	defaultDevJWTSecret  = "orderbeat-dev-jwt-secret-change-in-prod"
	defaultDevAgentToken = "dev-lan-token"
)

type Config struct {
	Port                string
	DatabaseURL         string
	JWTSecret           string
	AgentLANToken       string
	AppEnv              string
	DevOTPBypass         string
	LicensePublicKeyB64  string
	LicensePrivateKeyB64 string
	AIProvider           string
	GeminiAPIKey        string
	GeminiModel         string
	OpenAIAPIKey        string
	OpenAIBaseURL       string
	OpenAIModel         string
	AnthropicAPIKey     string
	AnthropicModel      string
	CORSAllowedOrigins  []string
	SMSWebhookURL       string
	MediaDir            string
	TrustProxyHeaders   bool
	SecretsKeyB64       string
	WebAuthnRPID        string
	WebAuthnOrigins     []string
	PublicWebURL        string // base URL of the web app, for links sent to retailers
	MediaS3Bucket       string
	MediaS3Prefix       string
}

func Load() Config {
	originsRaw := getenvDefault("CORS_ALLOWED_ORIGINS", "http://localhost:3000,http://127.0.0.1:3000")
	var origins []string
	for _, o := range strings.Split(originsRaw, ",") {
		if trimmed := strings.TrimSpace(o); trimmed != "" {
			origins = append(origins, trimmed)
		}
	}
	return Config{
		Port:                getenvDefault("PORT", "8080"),
		DatabaseURL:         getenvDefault("DATABASE_URL", "postgres://orderbeat_app:orderbeat_dev_pw@127.0.0.1:5432/orderbeat_dev?sslmode=disable"),
		JWTSecret:           getenvDefault("JWT_SECRET", defaultDevJWTSecret),
		AgentLANToken:       getenvDefault("AGENT_LAN_TOKEN", defaultDevAgentToken),
		AppEnv:              getenvDefault("APP_ENV", "production"),
		DevOTPBypass:         getenvDefault("DEV_OTP_CODE", "849201"),
		LicensePublicKeyB64:  os.Getenv("LICENSE_PUBLIC_KEY_B64"),
		LicensePrivateKeyB64: os.Getenv("LICENSE_PRIVATE_KEY_B64"),
		AIProvider:           getenvDefault("AI_PROVIDER", "auto"),
		GeminiAPIKey:        os.Getenv("GEMINI_API_KEY"),
		GeminiModel:         getenvDefault("GEMINI_MODEL", "gemini-2.0-flash"),
		OpenAIAPIKey:        os.Getenv("OPENAI_API_KEY"),
		OpenAIBaseURL:       getenvDefault("OPENAI_BASE_URL", "https://api.openai.com/v1"),
		OpenAIModel:         getenvDefault("OPENAI_MODEL", "gpt-4o-mini"),
		AnthropicAPIKey:     os.Getenv("ANTHROPIC_API_KEY"),
		AnthropicModel:      getenvDefault("ANTHROPIC_MODEL", "claude-sonnet-4-5"),
		CORSAllowedOrigins:  origins,
		SMSWebhookURL:       os.Getenv("SMS_WEBHOOK_URL"),
		MediaDir:            getenvDefault("MEDIA_DIR", "/tmp/orderbeat_media"),
		MediaS3Bucket:       os.Getenv("MEDIA_S3_BUCKET"),
		MediaS3Prefix:       getenvDefault("MEDIA_S3_PREFIX", "media"),
		TrustProxyHeaders:   strings.EqualFold(os.Getenv("TRUST_PROXY_HEADERS"), "true"),
		SecretsKeyB64:       os.Getenv("SECRETS_ENCRYPTION_KEY"),
		WebAuthnRPID:        getenvDefault("WEBAUTHN_RP_ID", "localhost"),
		WebAuthnOrigins:     splitList(getenvDefault("WEBAUTHN_ORIGINS", "http://localhost:3000")),
		PublicWebURL:        strings.TrimRight(getenvDefault("PUBLIC_WEB_URL", "http://localhost:3000"), "/"),
	}
}

// IsDev reports whether the server runs in an explicit local development mode.
// Anything else (including an unset APP_ENV) is treated as production so a
// forgotten variable can never switch on dev-only shortcuts.
func (c Config) IsDev() bool {
	switch strings.ToLower(strings.TrimSpace(c.AppEnv)) {
	case "dev", "development", "local", "test":
		return true
	}
	return false
}

// Validate enforces fail-fast secret and environment checks outside development mode.
func (c Config) Validate() error {
	if !c.IsDev() {
		if c.JWTSecret == "" || c.JWTSecret == defaultDevJWTSecret || len(c.JWTSecret) < 32 {
			return errors.New("production requires JWT_SECRET (>=32 chars, non-default)")
		}
		if c.AgentLANToken == defaultDevAgentToken {
			return errors.New("production cannot use default dev AGENT_LAN_TOKEN")
		}
		if strings.TrimSpace(c.LicensePrivateKeyB64) == "" || strings.TrimSpace(c.LicensePublicKeyB64) == "" {
			return errors.New("production requires LICENSE_PRIVATE_KEY_B64 and LICENSE_PUBLIC_KEY_B64")
		}
		if _, err := secrets.New(c.SecretsKeyB64); err != nil {
			return fmt.Errorf("production requires SECRETS_ENCRYPTION_KEY (base64, 32 bytes): %w", err)
		}
	}
	return nil
}

func getenvDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// SecretsBox returns the encryptor for stored provider secrets. Outside dev mode
// SECRETS_ENCRYPTION_KEY is mandatory (Validate enforces it); in dev a key is
// derived from JWT_SECRET so local setups need no extra variable.
func (c Config) SecretsBox() (*secrets.Box, error) {
	if strings.TrimSpace(c.SecretsKeyB64) != "" {
		return secrets.New(c.SecretsKeyB64)
	}
	if c.IsDev() {
		return secrets.NewDevBox(c.JWTSecret), nil
	}
	return nil, errors.New("SECRETS_ENCRYPTION_KEY is not set")
}

func splitList(raw string) []string {
	var out []string
	for _, v := range strings.Split(raw, ",") {
		if t := strings.TrimSpace(v); t != "" {
			out = append(out, t)
		}
	}
	return out
}
