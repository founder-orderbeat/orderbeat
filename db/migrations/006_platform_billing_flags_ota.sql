-- Migration 006: Per-user AI caps, WhatsApp credits, pricing & margins, NEFT/UTR payments,
-- trials, tenant feature flags, and signed .tcp builds with canary OTA rollout.

BEGIN;

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS ai_daily_credit_cap INTEGER CHECK (ai_daily_credit_cap IS NULL OR ai_daily_credit_cap >= 0);

ALTER TABLE companies
    ADD COLUMN IF NOT EXISTS wa_credit_balance INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS trial_ends_at TIMESTAMPTZ;

-- Global platform pricing (not tenant scoped)
CREATE TABLE IF NOT EXISTS platform_unit_costs (
    cost_key TEXT PRIMARY KEY CHECK (cost_key IN ('AI_CREDIT', 'WA_MESSAGE', 'STORAGE_GB_MONTH')),
    unit_cost_inr NUMERIC(12,4) NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
INSERT INTO platform_unit_costs (cost_key, unit_cost_inr) VALUES
    ('AI_CREDIT', 0.40), ('WA_MESSAGE', 0.35), ('STORAGE_GB_MONTH', 2.00)
ON CONFLICT (cost_key) DO NOTHING;

CREATE TABLE IF NOT EXISTS platform_plan_prices (
    plan_tier TEXT PRIMARY KEY,
    seat_price_inr_month NUMERIC(12,2) NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
INSERT INTO platform_plan_prices (plan_tier, seat_price_inr_month) VALUES
    ('TRIAL', 0), ('GROWTH', 499), ('PRO', 799), ('ENTERPRISE', 1199)
ON CONFLICT (plan_tier) DO NOTHING;

CREATE TABLE IF NOT EXISTS credit_pack_catalog (
    pack_code TEXT PRIMARY KEY,
    credit_type TEXT NOT NULL CHECK (credit_type IN ('AI', 'WHATSAPP')),
    credits INTEGER NOT NULL CHECK (credits > 0),
    price_inr NUMERIC(12,2) NOT NULL CHECK (price_inr >= 0),
    active BOOLEAN NOT NULL DEFAULT TRUE
);
INSERT INTO credit_pack_catalog (pack_code, credit_type, credits, price_inr) VALUES
    ('AI_1K', 'AI', 1000, 999), ('AI_5K', 'AI', 5000, 4499),
    ('WA_1K', 'WHATSAPP', 1000, 799), ('WA_5K', 'WHATSAPP', 5000, 3499)
ON CONFLICT (pack_code) DO NOTHING;

-- Tenant-scoped ledgers
CREATE TABLE IF NOT EXISTS credit_pack_ledger (
    id BIGSERIAL PRIMARY KEY,
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    credit_type TEXT NOT NULL CHECK (credit_type IN ('AI', 'WHATSAPP')),
    credits INTEGER NOT NULL,
    amount_inr NUMERIC(12,2) NOT NULL DEFAULT 0,
    source TEXT NOT NULL DEFAULT 'PLATFORM_GRANT' CHECK (source IN ('PLATFORM_GRANT', 'NEFT', 'TRIAL')),
    payment_id UUID,
    created_by UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_credit_pack_ledger_company ON credit_pack_ledger (company_id, created_at DESC);

CREATE TABLE IF NOT EXISTS wa_usage_ledger (
    id BIGSERIAL PRIMARY KEY,
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    message_type TEXT NOT NULL,
    credits_used INTEGER NOT NULL DEFAULT 1,
    balance_after INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_wa_usage_company ON wa_usage_ledger (company_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ai_usage_user_day ON ai_usage_ledger (company_id, user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS tenant_payments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    purpose TEXT NOT NULL CHECK (purpose IN ('RENEWAL', 'AI_PACK', 'WA_PACK')),
    pack_code TEXT,
    renewal_days INTEGER NOT NULL DEFAULT 0 CHECK (renewal_days >= 0),
    amount_inr NUMERIC(12,2) NOT NULL CHECK (amount_inr > 0),
    utr_reference TEXT NOT NULL UNIQUE,
    status TEXT NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'APPROVED', 'REJECTED')),
    submitted_by UUID REFERENCES users(id) ON DELETE SET NULL,
    reviewed_by UUID,
    review_note TEXT,
    submitted_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    reviewed_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_tenant_payments_status ON tenant_payments (company_id, status, submitted_at DESC);

-- Feature flags
CREATE TABLE IF NOT EXISTS platform_feature_flags (
    flag_key TEXT PRIMARY KEY CHECK (flag_key ~ '^[a-z][a-z0-9_]{2,48}$'),
    description TEXT NOT NULL DEFAULT '',
    default_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
INSERT INTO platform_feature_flags (flag_key, description, default_enabled) VALUES
    ('ai_copilot', 'AI order/receipt co-pilot drafts', TRUE),
    ('whatsapp_notifications', 'WhatsApp order & payment notifications', FALSE),
    ('gst_einvoice', 'GST IRN e-invoicing', FALSE),
    ('route_optimization', 'Beat/route optimization for vans', FALSE),
    ('van_sales', 'Van sales & EOD settlement', TRUE)
ON CONFLICT (flag_key) DO NOTHING;

CREATE TABLE IF NOT EXISTS tenant_feature_flags (
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    flag_key TEXT NOT NULL REFERENCES platform_feature_flags(flag_key) ON DELETE CASCADE,
    enabled BOOLEAN NOT NULL,
    updated_by UUID,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (company_id, flag_key)
);

-- Signed .tcp TDL builds & OTA (global)
CREATE TABLE IF NOT EXISTS tcp_builds (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    version TEXT NOT NULL UNIQUE,
    sha256_hex TEXT NOT NULL,
    size_bytes BIGINT NOT NULL,
    signature_b64 TEXT NOT NULL,
    release_notes TEXT NOT NULL DEFAULT '',
    channel TEXT NOT NULL DEFAULT 'BETA' CHECK (channel IN ('BETA', 'STABLE', 'REVOKED')),
    rollout_percent INTEGER NOT NULL DEFAULT 0 CHECK (rollout_percent BETWEEN 0 AND 100),
    artifact BYTEA NOT NULL,
    signed_by UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

DO $$
DECLARE
    tbl TEXT;
BEGIN
    FOREACH tbl IN ARRAY ARRAY['credit_pack_ledger', 'wa_usage_ledger', 'tenant_payments', 'tenant_feature_flags']
    LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY;', tbl);
        EXECUTE format('DROP POLICY IF EXISTS tenant_isolation_%I ON %I;', tbl, tbl);
        EXECUTE format(
            'CREATE POLICY tenant_isolation_%I ON %I USING (company_id = NULLIF(current_setting(''app.current_company_id'', true), '''')::uuid);',
            tbl, tbl
        );
    END LOOP;
END $$;

GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO orderbeat_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO orderbeat_app;

COMMIT;
