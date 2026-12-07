// Package platformcfg stores platform-wide provider integrations (AI, SMS,
// WhatsApp, email) in the platform_settings table, with secret fields encrypted.
package platformcfg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/db"
	"github.com/orderbeat/backend-api/backend/internal/secrets"
)

const integrationsKey = "integrations"

// SecretFields are the JSON keys whose values are encrypted at rest.
var SecretFields = []string{
	"gemini_api_key", "openai_api_key", "anthropic_api_key",
	"sms_api_key", "wa_access_token", "email_api_key",
}

// LoadIntegrations returns the stored integrations as a decrypted JSON object
// (empty when none are stored), unmarshalled into out.
func LoadIntegrations(ctx context.Context, store *db.Store, box *secrets.Box, out any) error {
	var raw []byte
	err := store.Pool.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key = $1`, integrationsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load integrations: %w", err)
	}
	obj := map[string]any{}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return fmt.Errorf("parse integrations: %w", err)
	}
	for _, k := range SecretFields {
		if v, ok := obj[k].(string); ok && v != "" {
			plain, err := box.Open(v)
			if err != nil {
				return fmt.Errorf("decrypt %s: %w", k, err)
			}
			obj[k] = plain
		}
	}
	b, _ := json.Marshal(obj)
	return json.Unmarshal(b, out)
}

// SaveIntegrations encrypts secret fields of in and stores it.
func SaveIntegrations(ctx context.Context, tx pgx.Tx, box *secrets.Box, in any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	obj := map[string]any{}
	if err := json.Unmarshal(b, &obj); err != nil {
		return err
	}
	for _, k := range SecretFields {
		if v, ok := obj[k].(string); ok && v != "" {
			sealed, err := box.Seal(v)
			if err != nil {
				return fmt.Errorf("encrypt %s: %w", k, err)
			}
			obj[k] = sealed
		}
	}
	enc, _ := json.Marshal(obj)
	_, err = tx.Exec(ctx, `
		INSERT INTO platform_settings (key, value, updated_at) VALUES ($1, $2::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, integrationsKey, string(enc))
	return err
}

// SealLegacyPlaintext encrypts any secret fields still stored as plain text.
// Called once at start-up; safe to run repeatedly.
func SealLegacyPlaintext(ctx context.Context, store *db.Store, box *secrets.Box) error {
	var raw []byte
	err := store.Pool.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key = $1`, integrationsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	obj := map[string]any{}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return err
	}
	changed := false
	for _, k := range SecretFields {
		if v, ok := obj[k].(string); ok && v != "" && !secrets.IsSealed(v) {
			sealed, err := box.Seal(v)
			if err != nil {
				return err
			}
			obj[k] = sealed
			changed = true
		}
	}
	if !changed {
		return nil
	}
	enc, _ := json.Marshal(obj)
	_, err = store.Pool.Exec(ctx, `UPDATE platform_settings SET value = $2::jsonb, updated_at = NOW() WHERE key = $1`, integrationsKey, string(enc))
	return err
}
