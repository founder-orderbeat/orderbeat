-- Project Quicksilver — Sprint 1: PostgreSQL 16 Core Schema, AI-Ready Foundations, RLS & Audit Logs
-- Target: PostgreSQL 16+

CREATE EXTENSION IF NOT EXISTS "pgcrypto";

-- 1. Companies & Tenant Context
CREATE TABLE IF NOT EXISTS companies (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code TEXT NOT NULL UNIQUE,
    legal_name TEXT NOT NULL,
    fy_label TEXT NOT NULL,
    tally_company_guid TEXT,
    is_read_only BOOLEAN NOT NULL DEFAULT FALSE,
    retailer_portal_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    ai_credit_balance INTEGER NOT NULL DEFAULT 2250,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 2. Users, Device Bindings, Sessions & Field Shifts
CREATE TABLE IF NOT EXISTS users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    full_name TEXT NOT NULL,
    phone_e164 TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('FIELD_REP', 'DELIVERY_EXEC', 'SALES_MGR', 'ACCOUNTANT', 'WAREHOUSE', 'ADMIN')),
    can_manage_sync BOOLEAN NOT NULL DEFAULT FALSE,
    status TEXT NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'SUSPENDED', 'INACTIVE')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, phone_e164)
);

CREATE TABLE IF NOT EXISTS user_devices (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device_fingerprint TEXT NOT NULL,
    device_label TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'REVOKED')),
    last_seen_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (user_id, device_fingerprint)
);

CREATE TABLE IF NOT EXISTS user_sessions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device_id UUID REFERENCES user_devices(id) ON DELETE SET NULL,
    token_jti UUID NOT NULL UNIQUE,
    state TEXT NOT NULL DEFAULT 'LOGGED_IN' CHECK (state IN ('LOGGED_IN', 'LOGGED_OUT', 'REVOKED')),
    pending_wal_on_logout INTEGER NOT NULL DEFAULT 0,
    logged_in_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    logged_out_at TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS field_shifts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    city_name TEXT NOT NULL,
    area_name TEXT NOT NULL,
    van_label TEXT,
    status TEXT NOT NULL DEFAULT 'SHIFT_ACTIVE' CHECK (status IN ('SHIFT_ACTIVE', 'SHIFT_ENDED')),
    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ended_at TIMESTAMPTZ
);

-- 3. Territories, Routes & Canonical Master Aliases (AI-Ready Mapping)
CREATE TABLE IF NOT EXISTS master_aliases (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    entity_type TEXT NOT NULL CHECK (entity_type IN ('LEDGER_PARTY', 'STOCK_ITEM', 'ROUTE_AREA', 'GODOWN_VAN')),
    canonical_code TEXT NOT NULL,
    alias_name TEXT NOT NULL,
    source_system TEXT NOT NULL DEFAULT 'TALLY_AI',
    confidence_score NUMERIC(4,3) NOT NULL DEFAULT 1.000,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, entity_type, alias_name)
);

-- 4. Parties, Stock Items & FEFO Batches
CREATE TABLE IF NOT EXISTS parties (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    party_code TEXT NOT NULL,
    name TEXT NOT NULL,
    ledger_group TEXT NOT NULL,
    city_name TEXT NOT NULL,
    area_name TEXT NOT NULL,
    phone TEXT,
    gstin TEXT,
    tax_mode TEXT NOT NULL DEFAULT 'CGST+SGST',
    credit_limit NUMERIC(14,2) NOT NULL DEFAULT 0,
    open_due NUMERIC(14,2) NOT NULL DEFAULT 0,
    last_order_at TIMESTAMPTZ,
    days_since_order INTEGER NOT NULL DEFAULT 0,
    geo_lat NUMERIC(9,6),
    geo_lng NUMERIC(9,6),
    geo_radius_m INTEGER NOT NULL DEFAULT 150,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, party_code)
);

CREATE TABLE IF NOT EXISTS stock_items (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    sku TEXT NOT NULL,
    name TEXT NOT NULL,
    stock_group TEXT NOT NULL,
    hsn_code TEXT,
    gst_rate NUMERIC(5,2) NOT NULL DEFAULT 18.00,
    box_qty INTEGER NOT NULL DEFAULT 12,
    wholesale_rate NUMERIC(14,2) NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, sku)
);

CREATE TABLE IF NOT EXISTS stock_batches (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    item_id UUID NOT NULL REFERENCES stock_items(id) ON DELETE CASCADE,
    godown_name TEXT NOT NULL,
    batch_code TEXT NOT NULL,
    expiry_date DATE,
    available_boxes NUMERIC(12,2) NOT NULL DEFAULT 0,
    reserved_boxes NUMERIC(12,2) NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, item_id, godown_name, batch_code)
);

-- 5. Idempotent Vouchers (Draft vs. Committed States + AI Provenance)
CREATE TABLE IF NOT EXISTS vouchers (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    app_sync_txn_id TEXT NOT NULL,
    tally_remote_id TEXT,
    tally_alter_id BIGINT,
    voucher_type TEXT NOT NULL CHECK (voucher_type IN ('SALES_ORDER', 'SALES_INVOICE', 'RECEIPT', 'DELIVERY_NOTE', 'VAN_EOD')),
    voucher_number TEXT NOT NULL,
    voucher_date DATE NOT NULL,
    party_id UUID REFERENCES parties(id) ON DELETE SET NULL,
    workflow_state TEXT NOT NULL DEFAULT 'DRAFT' CHECK (workflow_state IN ('DRAFT', 'PENDING_APPROVAL', 'COMMITTED', 'QUARANTINED')),
    sync_status TEXT NOT NULL DEFAULT 'QUEUED_OUTBOX' CHECK (sync_status IN ('LOCAL_ONLY', 'QUEUED_OUTBOX', 'SYNCED', 'FAILED_DLQ', 'CONFLICT')),
    origin_mode TEXT NOT NULL DEFAULT 'MANUAL' CHECK (origin_mode IN ('MANUAL', 'AI_DRAFT', 'VOICE_DRAFT')),
    ai_provenance JSONB,
    rule_reason_codes JSONB,
    gross_amount NUMERIC(14,2) NOT NULL DEFAULT 0,
    tax_amount NUMERIC(14,2) NOT NULL DEFAULT 0,
    net_amount NUMERIC(14,2) NOT NULL DEFAULT 0,
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, app_sync_txn_id)
);

-- 6. Sync Stream Watermarks, Conflict Quarantine, DLQ & Append-Only Audit Logs
CREATE TABLE IF NOT EXISTS sync_stream_watermarks (
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    stream_name TEXT NOT NULL,
    last_alter_id BIGINT NOT NULL DEFAULT 0,
    filter_hash TEXT,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (company_id, stream_name)
);

CREATE TABLE IF NOT EXISTS sync_conflicts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    voucher_id UUID REFERENCES vouchers(id) ON DELETE CASCADE,
    app_sync_txn_id TEXT NOT NULL,
    tally_remote_id TEXT,
    tally_alter_id BIGINT,
    reason_summary TEXT NOT NULL,
    app_snapshot JSONB NOT NULL,
    tally_snapshot JSONB NOT NULL,
    resolution_status TEXT NOT NULL DEFAULT 'OPEN' CHECK (resolution_status IN ('OPEN', 'KEPT_APP', 'KEPT_TALLY')),
    resolved_by UUID REFERENCES users(id) ON DELETE SET NULL,
    resolved_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS sync_dlq (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    voucher_id UUID REFERENCES vouchers(id) ON DELETE CASCADE,
    app_sync_txn_id TEXT NOT NULL,
    error_code TEXT NOT NULL,
    error_detail TEXT NOT NULL,
    suggested_alias TEXT,
    retry_count INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'FAILED_DLQ' CHECK (status IN ('FAILED_DLQ', 'RETRY_QUEUED', 'RESOLVED')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS audit_events (
    id BIGSERIAL PRIMARY KEY,
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    actor_user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    event_type TEXT NOT NULL,
    entity_type TEXT NOT NULL,
    entity_id TEXT NOT NULL,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 7. Row-Level Security (RLS) Enforcement on Tenant Tables
ALTER TABLE users ENABLE ROW LEVEL SECURITY;
ALTER TABLE user_sessions ENABLE ROW LEVEL SECURITY;
ALTER TABLE field_shifts ENABLE ROW LEVEL SECURITY;
ALTER TABLE master_aliases ENABLE ROW LEVEL SECURITY;
ALTER TABLE parties ENABLE ROW LEVEL SECURITY;
ALTER TABLE stock_items ENABLE ROW LEVEL SECURITY;
ALTER TABLE stock_batches ENABLE ROW LEVEL SECURITY;
ALTER TABLE vouchers ENABLE ROW LEVEL SECURITY;
ALTER TABLE sync_stream_watermarks ENABLE ROW LEVEL SECURITY;
ALTER TABLE sync_conflicts ENABLE ROW LEVEL SECURITY;
ALTER TABLE sync_dlq ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_events ENABLE ROW LEVEL SECURITY;

DO $$
DECLARE
    tbl TEXT;
BEGIN
    FOREACH tbl IN ARRAY ARRAY[
        'users', 'user_sessions', 'field_shifts', 'master_aliases',
        'parties', 'stock_items', 'stock_batches', 'vouchers',
        'sync_stream_watermarks', 'sync_conflicts', 'sync_dlq', 'audit_events'
    ]
    LOOP
        EXECUTE format('DROP POLICY IF EXISTS tenant_isolation_%I ON %I;', tbl, tbl);
        EXECUTE format(
            'CREATE POLICY tenant_isolation_%I ON %I USING (company_id = NULLIF(current_setting(''app.current_company_id'', true), '''')::uuid);',
            tbl, tbl
        );
    END LOOP;
END
$$;
