-- Roadmap Version 2 and 3: reorder links, order changes and rules, launches,
-- discounts, linked outlets and credit holds, no-order reasons, festivals,
-- device warnings.

-- Order states and origins used by the new features.
ALTER TABLE vouchers DROP CONSTRAINT IF EXISTS vouchers_workflow_state_check;
ALTER TABLE vouchers ADD CONSTRAINT vouchers_workflow_state_check
    CHECK (workflow_state IN ('DRAFT', 'PENDING_APPROVAL', 'COMMITTED', 'QUARANTINED', 'CANCELLED'));
ALTER TABLE vouchers DROP CONSTRAINT IF EXISTS vouchers_origin_mode_check;
ALTER TABLE vouchers ADD CONSTRAINT vouchers_origin_mode_check
    CHECK (origin_mode IN ('MANUAL', 'AI_DRAFT', 'VOICE_DRAFT', 'REORDER_LINK', 'SUGGESTED'));
ALTER TABLE vouchers ADD COLUMN IF NOT EXISTS cancelled_reason TEXT;
ALTER TABLE vouchers ADD COLUMN IF NOT EXISTS edited_at TIMESTAMPTZ;

-- 35. No-order reasons on visits.
ALTER TABLE visit_logs DROP CONSTRAINT IF EXISTS visit_logs_outcome_check;
ALTER TABLE visit_logs ADD CONSTRAINT visit_logs_outcome_check
    CHECK (outcome IN ('ORDER_TAKEN', 'SHOP_CLOSED', 'STOCK_AVAILABLE', 'OVERDUE_BLOCK', 'GEOFENCE_BLOCKED',
                       'STOCK_FULL', 'CASH_PROBLEM', 'COMPETITOR', 'OWNER_ABSENT', 'NO_ORDER_OTHER'));

-- 19. Reorder links for retailers (order between visits).
CREATE TABLE IF NOT EXISTS reorder_links (
    token TEXT PRIMARY KEY,
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    party_id UUID NOT NULL REFERENCES parties(id) ON DELETE CASCADE,
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    last_used_at TIMESTAMPTZ,
    orders_placed INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_reorder_links_party ON reorder_links (company_id, party_id);

-- 28. New-product launches.
CREATE TABLE IF NOT EXISTS launch_campaigns (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    item_id UUID NOT NULL REFERENCES stock_items(id) ON DELETE CASCADE,
    starts_on DATE NOT NULL,
    ends_on DATE NOT NULL,
    target_party_ids UUID[] NOT NULL DEFAULT '{}',
    intro_qty_base NUMERIC(18,4) NOT NULL DEFAULT 0,   -- 0 = one sale pack
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (ends_on >= starts_on)
);

-- 30. Discount guardrails and margins; 32. minimum order value.
ALTER TABLE stock_items ADD COLUMN IF NOT EXISTS cost_rate NUMERIC(14,4);   -- per rate unit
ALTER TABLE voucher_lines ADD COLUMN IF NOT EXISTS rep_discount_pct NUMERIC(5,2) NOT NULL DEFAULT 0;
ALTER TABLE company_policies
    ADD COLUMN IF NOT EXISTS max_rep_discount_pct NUMERIC(5,2) NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS min_order_value NUMERIC(14,2) NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS near_expiry_days INTEGER NOT NULL DEFAULT 45;

-- 37. Owners with several shops; credit holds.
ALTER TABLE parties ADD COLUMN IF NOT EXISTS owner_group TEXT;
ALTER TABLE parties ADD COLUMN IF NOT EXISTS credit_hold BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE parties ADD COLUMN IF NOT EXISTS credit_hold_note TEXT;
CREATE INDEX IF NOT EXISTS idx_parties_owner_group ON parties (company_id, owner_group) WHERE owner_group IS NOT NULL;

-- 33. Festivals and seasons that change demand.
CREATE TABLE IF NOT EXISTS festival_calendar (
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    starts_on DATE NOT NULL,
    ends_on DATE NOT NULL,
    PRIMARY KEY (company_id, name, starts_on),
    CHECK (ends_on >= starts_on)
);

-- 38. Lost or shared phones: what each phone still has to send.
ALTER TABLE user_devices
    ADD COLUMN IF NOT EXISTS pending_items INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS oldest_pending_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS app_version TEXT;

DO $$
DECLARE tbl TEXT;
BEGIN
    FOREACH tbl IN ARRAY ARRAY['reorder_links', 'launch_campaigns', 'festival_calendar'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', tbl);
        EXECUTE format('DROP POLICY IF EXISTS tenant_isolation_%I ON %I', tbl, tbl);
        EXECUTE format('CREATE POLICY tenant_isolation_%I ON %I USING (company_id = NULLIF(current_setting(''app.current_company_id'', true), '''')::uuid)', tbl, tbl);
        EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO orderbeat_app', tbl);
    END LOOP;
END
$$;
