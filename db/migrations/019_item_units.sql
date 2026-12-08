-- Units of measure per item, mirroring Tally: a base (smallest) unit plus larger
-- units with their size in base units (e.g. Pcs=1, Box=12, Case=144).
-- Quantities on order lines are stored in base units; prices are quoted per rate_unit.

ALTER TABLE stock_items
    ADD COLUMN IF NOT EXISTS base_unit TEXT,
    ADD COLUMN IF NOT EXISTS rate_unit TEXT,
    ADD COLUMN IF NOT EXISTS sale_unit TEXT,          -- smallest pack reps may sell (suggestions round to it)
    ADD COLUMN IF NOT EXISTS tally_base_units TEXT;   -- the item's BASEUNITS in Tally (simple or compound name)

CREATE TABLE IF NOT EXISTS item_units (
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    item_id UUID NOT NULL REFERENCES stock_items(id) ON DELETE CASCADE,
    unit_name TEXT NOT NULL,
    factor NUMERIC(18,6) NOT NULL CHECK (factor > 0),
    PRIMARY KEY (item_id, unit_name)
);
CREATE INDEX IF NOT EXISTS idx_item_units_company ON item_units (company_id);

-- Tally unit masters (simple and compound) as last imported, used to read item units
-- and to write quantities back in Tally's own format.
CREATE TABLE IF NOT EXISTS tally_units (
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    is_simple BOOLEAN NOT NULL DEFAULT TRUE,
    first_unit TEXT,
    second_unit TEXT,
    conversion NUMERIC(18,6),
    PRIMARY KEY (company_id, name)
);

-- Company-specific words for units ("strip" -> Box); built-in defaults live in code.
CREATE TABLE IF NOT EXISTS unit_aliases (
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    alias TEXT NOT NULL,
    unit_name TEXT NOT NULL,
    PRIMARY KEY (company_id, alias)
);

ALTER TABLE voucher_lines
    ADD COLUMN IF NOT EXISTS qty_base NUMERIC(18,4),
    ADD COLUMN IF NOT EXISTS qty_entered JSONB,       -- e.g. [{"unit":"Case","qty":2},{"unit":"Box","qty":3}]
    ADD COLUMN IF NOT EXISTS rate_unit TEXT,
    ADD COLUMN IF NOT EXISTS free_qty_base NUMERIC(18,4) NOT NULL DEFAULT 0;

-- Existing items keep today's behaviour: pieces, boxes of box_qty, priced per Box.
UPDATE stock_items SET
    base_unit = CASE WHEN box_qty > 1 THEN 'Pcs' ELSE 'Box' END,
    rate_unit = 'Box',
    sale_unit = CASE WHEN box_qty > 1 THEN 'Pcs' ELSE 'Box' END
WHERE base_unit IS NULL;

INSERT INTO item_units (company_id, item_id, unit_name, factor)
SELECT company_id, id, base_unit, 1 FROM stock_items
ON CONFLICT DO NOTHING;
INSERT INTO item_units (company_id, item_id, unit_name, factor)
SELECT company_id, id, 'Box', box_qty FROM stock_items WHERE box_qty > 1
ON CONFLICT DO NOTHING;

-- Existing order lines: base quantity from boxes and loose pieces.
UPDATE voucher_lines vl SET
    qty_base = CASE WHEN si.box_qty > 1 THEN vl.boxes * si.box_qty + vl.loose_pcs ELSE vl.boxes END,
    free_qty_base = CASE WHEN si.box_qty > 1 THEN vl.free_boxes * si.box_qty ELSE vl.free_boxes END,
    rate_unit = 'Box'
FROM stock_items si
WHERE si.id = vl.item_id AND vl.qty_base IS NULL;

DO $$
DECLARE tbl TEXT;
BEGIN
    FOREACH tbl IN ARRAY ARRAY['item_units', 'tally_units', 'unit_aliases'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', tbl);
        EXECUTE format('DROP POLICY IF EXISTS tenant_isolation_%I ON %I', tbl, tbl);
        EXECUTE format('CREATE POLICY tenant_isolation_%I ON %I USING (company_id = NULLIF(current_setting(''app.current_company_id'', true), '''')::uuid)', tbl, tbl);
        EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO orderbeat_app', tbl);
    END LOOP;
END
$$;
