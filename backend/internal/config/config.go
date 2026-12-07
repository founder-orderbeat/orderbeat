package config

import (
	"errors"
	"os"
	"strings"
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
		AppEnv:              getenvDefault("APP_ENV", "dev"),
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
		AnthropicModel:      getenvDefault("ANTHROPIC_MODEL", "claude-3-5-sonnet-latest"),
		CORSAllowedOrigins:  origins,
		SMSWebhookURL:       os.Getenv("SMS_WEBHOOK_URL"),
		MediaDir:            getenvDefault("MEDIA_DIR", "/tmp/orderbeat_media"),
	}
}

// Validate enforces fail-fast secret and environment checks outside development mode.
func (c Config) Validate() error {
	if strings.EqualFold(c.AppEnv, "prod") || strings.EqualFold(c.AppEnv, "production") {
		if c.JWTSecret == "" || c.JWTSecret == defaultDevJWTSecret || len(c.JWTSecret) < 32 {
			return errors.New("production requires JWT_SECRET (>=32 chars, non-default)")
		}
		if c.AgentLANToken == defaultDevAgentToken {
			return errors.New("production cannot use default dev AGENT_LAN_TOKEN")
		}
		if strings.TrimSpace(c.LicensePrivateKeyB64) == "" || strings.TrimSpace(c.LicensePublicKeyB64) == "" {
			return errors.New("production requires LICENSE_PRIVATE_KEY_B64 and LICENSE_PUBLIC_KEY_B64")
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
