-- E-invoices (IRN) and e-way bills through a GST provider. The token is
-- stored encrypted (internal/secrets). See backend/internal/httpapi/einvoice.go.
CREATE TABLE IF NOT EXISTS einvoice_settings (
    company_id UUID PRIMARY KEY REFERENCES companies(id) ON DELETE CASCADE,
    mode TEXT NOT NULL DEFAULT 'OFF' CHECK (mode IN ('OFF', 'TEST', 'LIVE')),
    token_sealed TEXT NOT NULL DEFAULT '',
    seller_address TEXT NOT NULL DEFAULT '',
    seller_place TEXT NOT NULL DEFAULT '',
    seller_pincode TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
ALTER TABLE einvoice_settings ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_einvoice_settings ON einvoice_settings;
CREATE POLICY tenant_isolation_einvoice_settings ON einvoice_settings USING (company_id = NULLIF(current_setting('app.current_company_id', true), '')::uuid);
GRANT SELECT, INSERT, UPDATE, DELETE ON einvoice_settings TO orderbeat_app;
DO $$
BEGIN
    IF (SELECT o.rolname FROM pg_class c JOIN pg_roles o ON o.oid = c.relowner WHERE c.oid = 'einvoice_settings'::regclass) = 'orderbeat_app' THEN
        ALTER TABLE einvoice_settings FORCE ROW LEVEL SECURITY;
    END IF;
END
$$;

ALTER TABLE invoice_irn_records
    ADD COLUMN IF NOT EXISTS ack_date TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS signed_qr TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS is_test BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS ewb_no TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS ewb_date TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS ewb_valid_till TEXT NOT NULL DEFAULT '';
