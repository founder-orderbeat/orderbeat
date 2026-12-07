-- Real WebAuthn passkeys. Placeholder rows written by the old stub are removed:
-- they never held a usable public key.
DELETE FROM user_passkeys WHERE public_key_cbor = convert_to('passkey-cbor-placeholder', 'UTF8');

ALTER TABLE user_passkeys
    ADD COLUMN IF NOT EXISTS credential_json JSONB,
    ADD COLUMN IF NOT EXISTS last_used_at TIMESTAMPTZ;

-- Short-lived challenge state between the begin and finish steps of a ceremony.
CREATE TABLE IF NOT EXISTS webauthn_sessions (
    id UUID PRIMARY KEY,
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id UUID REFERENCES users(id) ON DELETE CASCADE,
    purpose TEXT NOT NULL CHECK (purpose IN ('REGISTER', 'LOGIN')),
    session_data JSONB NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_webauthn_sessions_expiry ON webauthn_sessions (expires_at);

ALTER TABLE webauthn_sessions ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_webauthn_sessions ON webauthn_sessions;
CREATE POLICY tenant_isolation_webauthn_sessions ON webauthn_sessions
    USING (company_id = NULLIF(current_setting('app.current_company_id', true), '')::uuid);
GRANT SELECT, INSERT, UPDATE, DELETE ON webauthn_sessions TO orderbeat_app;
