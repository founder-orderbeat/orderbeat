-- 028: Tally fields each company switches on or off (Tally Fields page).
-- See backend/internal/httpapi/tally_fields.go.

-- One row per field a company has changed from its default, plus every custom
-- field (Tally UDF) found in, or typed in for, that company. Nothing here is
-- shared between companies: the same field name can mean different things.
CREATE TABLE IF NOT EXISTS tally_fields (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    entity TEXT NOT NULL CHECK (entity IN ('CUSTOMER', 'ITEM')),
    std_key TEXT NOT NULL DEFAULT '',          -- set for a standard field: its key in the built-in list
    tally_name TEXT NOT NULL DEFAULT '',       -- set for a custom field: its name in Tally
    label TEXT NOT NULL DEFAULT '',
    target TEXT NOT NULL DEFAULT '',           -- custom: OrderBeat column, or '' for an extra field of its own
    mode TEXT NOT NULL DEFAULT 'OFF' CHECK (mode IN ('OFF', 'FROM_TALLY', 'TO_TALLY', 'BOTH')),
    udf_type TEXT NOT NULL DEFAULT '',         -- as Tally reports it; needed to write the field
    udf_index INT NOT NULL DEFAULT 0,
    samples JSONB NOT NULL DEFAULT '[]'::jsonb,
    found_in_tally BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK ((std_key <> '') <> (tally_name <> ''))
);
CREATE UNIQUE INDEX IF NOT EXISTS tally_fields_std ON tally_fields (company_id, entity, std_key) WHERE std_key <> '';
CREATE UNIQUE INDEX IF NOT EXISTS tally_fields_custom ON tally_fields (company_id, entity, upper(tally_name)) WHERE tally_name <> '';

-- Work asked of the connector: read all records again (after a field is
-- switched on), or look for custom fields. A token is cleared when done.
CREATE TABLE IF NOT EXISTS tally_field_state (
    company_id UUID PRIMARY KEY REFERENCES companies(id) ON DELETE CASCADE,
    resync_party TEXT NOT NULL DEFAULT '',
    resync_item TEXT NOT NULL DEFAULT '',
    discover TEXT NOT NULL DEFAULT '',
    discovered_at TIMESTAMPTZ,
    discovered_count INT NOT NULL DEFAULT 0
);

DO $$
DECLARE tbl TEXT;
BEGIN
    FOREACH tbl IN ARRAY ARRAY['tally_fields', 'tally_field_state'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', tbl);
        EXECUTE format('DROP POLICY IF EXISTS tenant_isolation_%I ON %I', tbl, tbl);
        EXECUTE format('CREATE POLICY tenant_isolation_%I ON %I USING (company_id = NULLIF(current_setting(''app.current_company_id'', true), '''')::uuid)', tbl, tbl);
        EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO orderbeat_app', tbl);
        -- As in 025: hold the app to the rule even if its login owns the table.
        IF (SELECT o.rolname FROM pg_class c JOIN pg_roles o ON o.oid = c.relowner WHERE c.oid = tbl::regclass) = 'orderbeat_app' THEN
            EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', tbl);
        END IF;
    END LOOP;
END
$$;

-- Values of extra fields, by tally_fields.id. No migration per field.
ALTER TABLE parties ADD COLUMN IF NOT EXISTS extra_fields JSONB NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE stock_items ADD COLUMN IF NOT EXISTS extra_fields JSONB NOT NULL DEFAULT '{}'::jsonb;

-- An add-on build only pauses sync for older versions when marked required.
ALTER TABLE tcp_builds ADD COLUMN IF NOT EXISTS required BOOLEAN NOT NULL DEFAULT FALSE;
