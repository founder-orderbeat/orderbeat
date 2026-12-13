-- Tally's ledger groups, stock groups and godowns, each with its parent, as the
-- connector or add-on reads them. Settings > Tally Mapping offers them as a
-- tree, and a selected group stands for itself and every group under it.
-- See backend/internal/httpapi/tally_lists.go.
CREATE TABLE IF NOT EXISTS tally_lists (
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('LEDGER_GROUP', 'STOCK_GROUP', 'GODOWN')),
    name TEXT NOT NULL,
    parent TEXT NOT NULL DEFAULT '',
    read_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (company_id, kind, name)
);

DO $$
DECLARE tbl TEXT := 'tally_lists';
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
