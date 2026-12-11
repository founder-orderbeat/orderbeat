-- Stock by godown and batch as Tally has it, and which of it each invoice
-- line takes. See backend/internal/httpapi/batches.go.
CREATE TABLE IF NOT EXISTS tally_stock (
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    item_id UUID NOT NULL REFERENCES stock_items(id) ON DELETE CASCADE,
    godown_name TEXT NOT NULL,
    batch_code TEXT NOT NULL DEFAULT '',   -- '' = the item is not kept by batch
    expiry_date DATE,
    qty_base NUMERIC(18,4) NOT NULL,       -- in the item's base unit
    read_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (company_id, item_id, godown_name, batch_code)
);
CREATE TABLE IF NOT EXISTS voucher_line_batches (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    voucher_line_id UUID NOT NULL REFERENCES voucher_lines(id) ON DELETE CASCADE,
    position INT NOT NULL DEFAULT 0,
    godown_name TEXT NOT NULL,
    batch_code TEXT NOT NULL DEFAULT '',
    expiry_date DATE,
    qty_base NUMERIC(18,4) NOT NULL CHECK (qty_base > 0)
);
CREATE INDEX IF NOT EXISTS idx_voucher_line_batches_line ON voucher_line_batches (voucher_line_id);

DO $$
DECLARE tbl TEXT;
BEGIN
    FOREACH tbl IN ARRAY ARRAY['tally_stock', 'voucher_line_batches'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', tbl);
        EXECUTE format('DROP POLICY IF EXISTS tenant_isolation_%I ON %I', tbl, tbl);
        EXECUTE format('CREATE POLICY tenant_isolation_%I ON %I USING (company_id = NULLIF(current_setting(''app.current_company_id'', true), '''')::uuid)', tbl, tbl);
        EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO orderbeat_app', tbl);
        IF (SELECT o.rolname FROM pg_class c JOIN pg_roles o ON o.oid = c.relowner WHERE c.oid = tbl::regclass) = 'orderbeat_app' THEN
            EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', tbl);
        END IF;
    END LOOP;
END
$$;

ALTER TABLE company_policies ADD COLUMN IF NOT EXISTS track_batches BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE company_policies ADD COLUMN IF NOT EXISTS default_godown TEXT NOT NULL DEFAULT '';
