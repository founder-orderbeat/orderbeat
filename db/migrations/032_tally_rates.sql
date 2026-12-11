-- Prices read from Tally: an item's selling price and its price levels, each
-- from a date. See backend/internal/httpapi/tally_rates.go.
CREATE TABLE IF NOT EXISTS tally_rates (
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    item_id UUID NOT NULL REFERENCES stock_items(id) ON DELETE CASCADE,
    price_list TEXT NOT NULL DEFAULT '',   -- '' = the item's own rate
    starts_on DATE NOT NULL,
    rate NUMERIC(14,4) NOT NULL,           -- per the item's rate unit; 0 = the price ends
    discount_pct NUMERIC(5,2) NOT NULL DEFAULT 0,
    applied BOOLEAN NOT NULL DEFAULT FALSE, -- its date has come and it is in use
    PRIMARY KEY (company_id, item_id, price_list, starts_on)
);
CREATE INDEX IF NOT EXISTS idx_tally_rates_due ON tally_rates (company_id, starts_on) WHERE NOT applied;
ALTER TABLE tally_rates ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_tally_rates ON tally_rates;
CREATE POLICY tenant_isolation_tally_rates ON tally_rates USING (company_id = NULLIF(current_setting('app.current_company_id', true), '')::uuid);
GRANT SELECT, INSERT, UPDATE, DELETE ON tally_rates TO orderbeat_app;
DO $$
BEGIN
    IF (SELECT o.rolname FROM pg_class c JOIN pg_roles o ON o.oid = c.relowner WHERE c.oid = 'tally_rates'::regclass) = 'orderbeat_app' THEN
        ALTER TABLE tally_rates FORCE ROW LEVEL SECURITY;
    END IF;
END
$$;

-- A price list read from Tally is changed only there.
ALTER TABLE price_lists ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'ORDERBEAT' CHECK (source IN ('ORDERBEAT', 'TALLY'));

-- What the connector can read, so a newer one reads every record again once.
ALTER TABLE tally_field_state ADD COLUMN IF NOT EXISTS reads INT NOT NULL DEFAULT 1;
