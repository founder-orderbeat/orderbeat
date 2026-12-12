-- Sales and tax ledgers as Tally has them, reported by the connector, so a
-- company can choose which ledger each GST rate posts to.
-- See backend/internal/httpapi/ledger_map.go.
CREATE TABLE IF NOT EXISTS tally_account_ledgers (
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('SALES', 'TAX')),
    duty_head TEXT NOT NULL DEFAULT '',
    rate NUMERIC(6,2) NOT NULL DEFAULT 0,
    read_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (company_id, name)
);

DO $$
DECLARE tbl TEXT := 'tally_account_ledgers';
BEGIN
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('DROP POLICY IF EXISTS tenant_isolation_%I ON %I', tbl, tbl);
    EXECUTE format('CREATE POLICY tenant_isolation_%I ON %I USING (company_id = NULLIF(current_setting(''app.current_company_id'', true), '''')::uuid)', tbl, tbl);
    EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO orderbeat_app', tbl);
    IF (SELECT o.rolname FROM pg_class c JOIN pg_roles o ON o.oid = c.relowner WHERE c.oid = tbl::regclass) = 'orderbeat_app' THEN
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', tbl);
    END IF;
END
$$;
