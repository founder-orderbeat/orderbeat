-- Platform-wide settings (provider integrations, etc.) get their own table instead of
-- living inside the platform company's ledger_mappings JSON. Secret fields inside
-- `value` are stored encrypted by the API ("enc:v1:..."), never as plain text.
CREATE TABLE IF NOT EXISTS platform_settings (
    key        TEXT PRIMARY KEY,
    value      JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

GRANT SELECT, INSERT, UPDATE, DELETE ON platform_settings TO orderbeat_app;

-- Move existing integrations out of ledger_mappings. The API encrypts any
-- remaining plain-text secrets the first time it starts after this migration.
INSERT INTO platform_settings (key, value)
SELECT 'integrations', cp.ledger_mappings -> '_platform_integrations'
FROM company_policies cp
WHERE cp.company_id = '00000000-0000-0000-0000-0000000000ff'
  AND cp.ledger_mappings ? '_platform_integrations'
ON CONFLICT (key) DO NOTHING;

UPDATE company_policies
SET ledger_mappings = ledger_mappings - '_platform_integrations'
WHERE company_id = '00000000-0000-0000-0000-0000000000ff'
  AND ledger_mappings ? '_platform_integrations';
