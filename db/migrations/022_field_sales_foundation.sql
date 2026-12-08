-- Roadmap items 5-18: price lists, returns, partial deliveries, substitute reps,
-- Tally sales history, overnight plans, suggestion measurement and KPIs.

-- 5. Price lists by shop type -------------------------------------------------
-- A customer may be on a price list (e.g. "Wholesale", "Modern Trade"). Items on
-- that list are priced from it; anything else falls back to the item's rate.
CREATE TABLE IF NOT EXISTS price_lists (
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    description TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (company_id, name)
);
CREATE TABLE IF NOT EXISTS price_list_rates (
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    price_list TEXT NOT NULL,
    item_id UUID NOT NULL REFERENCES stock_items(id) ON DELETE CASCADE,
    rate NUMERIC(14,4) NOT NULL CHECK (rate >= 0),    -- per the item's rate unit
    discount_pct NUMERIC(5,2) NOT NULL DEFAULT 0 CHECK (discount_pct >= 0 AND discount_pct < 100),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (company_id, price_list, item_id),
    FOREIGN KEY (company_id, price_list) REFERENCES price_lists(company_id, name) ON DELETE CASCADE ON UPDATE CASCADE
);
ALTER TABLE parties ADD COLUMN IF NOT EXISTS price_list TEXT;
ALTER TABLE parties ADD COLUMN IF NOT EXISTS shop_type TEXT;
-- A scheme can be limited to one price list; NULL = every customer.
ALTER TABLE scheme_slabs ADD COLUMN IF NOT EXISTS price_list TEXT;
ALTER TABLE voucher_lines ADD COLUMN IF NOT EXISTS price_list TEXT;
ALTER TABLE voucher_lines ADD COLUMN IF NOT EXISTS discount_pct NUMERIC(5,2) NOT NULL DEFAULT 0;

-- 6. Returns and damages ------------------------------------------------------
CREATE TABLE IF NOT EXISTS stock_returns (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    party_id UUID NOT NULL REFERENCES parties(id) ON DELETE CASCADE,
    item_id UUID NOT NULL REFERENCES stock_items(id) ON DELETE CASCADE,
    qty_base NUMERIC(18,4) NOT NULL CHECK (qty_base > 0),
    reason TEXT NOT NULL CHECK (reason IN ('DAMAGED', 'EXPIRED', 'UNSOLD', 'WRONG_ITEM', 'OTHER')),
    notes TEXT,
    voucher_id UUID REFERENCES vouchers(id) ON DELETE SET NULL,
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    app_sync_txn_id TEXT,
    returned_on DATE NOT NULL DEFAULT CURRENT_DATE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, app_sync_txn_id)
);
CREATE INDEX IF NOT EXISTS idx_stock_returns_party ON stock_returns (company_id, party_id, returned_on DESC);

-- 7. Partial deliveries -------------------------------------------------------
-- NULL = not yet delivered; less than qty_base = partly delivered.
ALTER TABLE voucher_lines ADD COLUMN IF NOT EXISTS delivered_qty_base NUMERIC(18,4);
ALTER TABLE vouchers ADD COLUMN IF NOT EXISTS delivery_status TEXT NOT NULL DEFAULT 'PENDING';
DO $$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'vouchers_delivery_status_chk') THEN
        ALTER TABLE vouchers ADD CONSTRAINT vouchers_delivery_status_chk
            CHECK (delivery_status IN ('PENDING', 'PARTIAL', 'DELIVERED', 'CANCELLED'));
    END IF;
END $$;

-- 8. Substitute reps ----------------------------------------------------------
CREATE TABLE IF NOT EXISTS rep_substitutions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    absent_user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    substitute_user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    from_date DATE NOT NULL,
    to_date DATE NOT NULL,
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (to_date >= from_date),
    CHECK (absent_user_id <> substitute_user_id)
);
CREATE INDEX IF NOT EXISTS idx_rep_subs_sub ON rep_substitutions (company_id, substitute_user_id, from_date, to_date);
-- Who gets the credit for an order: the beat's own rep, even when a stand-in took it.
ALTER TABLE vouchers ADD COLUMN IF NOT EXISTS credited_user_id UUID REFERENCES users(id) ON DELETE SET NULL;
UPDATE vouchers SET credited_user_id = created_by WHERE credited_user_id IS NULL;

-- 10. Tally sales history -----------------------------------------------------
CREATE TABLE IF NOT EXISTS sales_history (
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    tally_voucher_key TEXT NOT NULL,          -- GUID or number+date from Tally
    line_no INTEGER NOT NULL,
    voucher_date DATE NOT NULL,
    party_id UUID REFERENCES parties(id) ON DELETE CASCADE,
    item_id UUID REFERENCES stock_items(id) ON DELETE CASCADE,
    party_name TEXT NOT NULL,
    item_name TEXT NOT NULL,
    qty_base NUMERIC(18,4) NOT NULL DEFAULT 0,
    amount NUMERIC(14,2) NOT NULL DEFAULT 0,
    imported_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (company_id, tally_voucher_key, line_no)
);
CREATE INDEX IF NOT EXISTS idx_sales_history_party ON sales_history (company_id, party_id, voucher_date DESC);
ALTER TABLE company_policies
    ADD COLUMN IF NOT EXISTS history_import_from DATE,        -- set by the admin to request an import
    ADD COLUMN IF NOT EXISTS history_import_status TEXT,       -- REQUESTED | RUNNING | DONE | FAILED
    ADD COLUMN IF NOT EXISTS history_import_note TEXT,
    ADD COLUMN IF NOT EXISTS history_imported_through DATE;

-- 11-14. Overnight plans ------------------------------------------------------
CREATE TABLE IF NOT EXISTS rep_plans (
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    plan_date DATE NOT NULL,
    payload JSONB NOT NULL,
    generated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (company_id, user_id, plan_date)
);

-- 17. KPIs chosen per company -------------------------------------------------
ALTER TABLE company_policies ADD COLUMN IF NOT EXISTS rep_kpis TEXT[] NOT NULL
    DEFAULT ARRAY['ORDER_VALUE', 'SHOPS_COVERED', 'COLLECTIONS'];

-- 18. Measurement -------------------------------------------------------------
CREATE TABLE IF NOT EXISTS suggestion_events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    party_id UUID NOT NULL REFERENCES parties(id) ON DELETE CASCADE,
    item_id UUID NOT NULL REFERENCES stock_items(id) ON DELETE CASCADE,
    plan_date DATE NOT NULL,
    source TEXT NOT NULL DEFAULT 'USUAL',     -- USUAL | NEARBY | NUDGE | EXPIRY | LAUNCH
    suggested_qty_base NUMERIC(18,4) NOT NULL DEFAULT 0,
    ordered_qty_base NUMERIC(18,4),
    voucher_id UUID REFERENCES vouchers(id) ON DELETE SET NULL,
    not_relevant BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, party_id, item_id, plan_date, source)
);
ALTER TABLE users ADD COLUMN IF NOT EXISTS in_ai_pilot BOOLEAN NOT NULL DEFAULT FALSE;

DO $$
DECLARE tbl TEXT;
BEGIN
    FOREACH tbl IN ARRAY ARRAY['price_lists', 'price_list_rates', 'stock_returns', 'rep_substitutions',
                               'sales_history', 'rep_plans', 'suggestion_events'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', tbl);
        EXECUTE format('DROP POLICY IF EXISTS tenant_isolation_%I ON %I', tbl, tbl);
        EXECUTE format('CREATE POLICY tenant_isolation_%I ON %I USING (company_id = NULLIF(current_setting(''app.current_company_id'', true), '''')::uuid)', tbl, tbl);
        EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO orderbeat_app', tbl);
    END LOOP;
END
$$;
