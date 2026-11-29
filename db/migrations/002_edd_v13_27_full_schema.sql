-- Project Quicksilver (TallyFlow Agentic) — EDD-2026-001 v13.27 Full 35-Table Schema Completion
-- Extends 001_sprint1_core_and_ai_ready.sql (14 tables) with 21 domain, licensing, route, POD, AI, and auth tables.
-- Target: PostgreSQL 16+

-- 0. Schema enhancements on Sprint 1 core tables for v13.27 canonical IDs, provenance & RLS
ALTER TABLE companies
    ADD COLUMN IF NOT EXISTS workspace_code TEXT UNIQUE,
    ADD COLUMN IF NOT EXISTS state_code TEXT NOT NULL DEFAULT '29',
    ADD COLUMN IF NOT EXISTS license_status TEXT NOT NULL DEFAULT 'ACTIVE'
        CHECK (license_status IN ('ACTIVE', 'GRACE_PERIOD', 'READ_ONLY_EXPIRED', 'SUSPENDED'));

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS email TEXT;

ALTER TABLE user_devices
    ADD COLUMN IF NOT EXISTS company_id UUID REFERENCES companies(id) ON DELETE CASCADE;

ALTER TABLE parties
    ADD COLUMN IF NOT EXISTS state_code TEXT NOT NULL DEFAULT '29',
    ADD COLUMN IF NOT EXISTS credit_days INTEGER NOT NULL DEFAULT 15,
    ADD COLUMN IF NOT EXISTS territory_id UUID,
    ADD COLUMN IF NOT EXISTS is_active BOOLEAN NOT NULL DEFAULT TRUE;

ALTER TABLE vouchers
    ADD COLUMN IF NOT EXISTS source_prompt TEXT,
    ADD COLUMN IF NOT EXISTS confidence_score NUMERIC(4,3),
    ADD COLUMN IF NOT EXISTS ambiguity_flag BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS referenced_ids JSONB,
    ADD COLUMN IF NOT EXISTS approved_by UUID REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS approved_at TIMESTAMPTZ;

-- 15. Company Policies (Geofence, Photo Proof, 6 Conflict Rules, Ledger Mappings)
CREATE TABLE IF NOT EXISTS company_policies (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL UNIQUE REFERENCES companies(id) ON DELETE CASCADE,
    geofence_radius_m INTEGER NOT NULL DEFAULT 150,
    enforce_geofence_block BOOLEAN NOT NULL DEFAULT TRUE,
    require_shop_closed_photo BOOLEAN NOT NULL DEFAULT TRUE,
    conflict_preset TEXT NOT NULL DEFAULT 'HYBRID' CHECK (conflict_preset IN ('HYBRID', 'TALLY_FIRST', 'APP_FIRST', 'CUSTOM')),
    conflict_priority_rules JSONB NOT NULL DEFAULT '{
        "ledger_master": "TALLY_WINS",
        "stock_rate": "TALLY_WINS",
        "credit_limit": "TALLY_WINS",
        "sales_order": "QUARANTINE_COLLISION",
        "sales_invoice": "TALLY_WINS",
        "receipt": "QUARANTINE_COLLISION"
    }'::jsonb,
    ledger_mappings JSONB NOT NULL DEFAULT '{
        "cash_ledger": "Cash-in-Hand",
        "bank_ledger": "HDFC Bank Current A/c",
        "cgst_ledger": "Output CGST",
        "sgst_ledger": "Output SGST",
        "igst_ledger": "Output IGST"
    }'::jsonb,
    wal_retention_hours INTEGER NOT NULL DEFAULT 72,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 16. Financial Year Splits (April 1 FY Split Wizard)
CREATE TABLE IF NOT EXISTS company_fy_splits (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    from_fy_label TEXT NOT NULL,
    to_fy_label TEXT NOT NULL,
    split_effective_date DATE NOT NULL,
    target_company_id UUID REFERENCES companies(id) ON DELETE SET NULL,
    carry_open_bills BOOLEAN NOT NULL DEFAULT TRUE,
    carry_closing_stock BOOLEAN NOT NULL DEFAULT TRUE,
    status TEXT NOT NULL DEFAULT 'COMPLETED' CHECK (status IN ('PLANNED', 'IN_PROGRESS', 'COMPLETED', 'FAILED')),
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 17. Hybrid SaaS & On-Prem Ed25519 Licensing
CREATE TABLE IF NOT EXISTS tenant_licenses (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    license_id TEXT NOT NULL UNIQUE,
    deployment_mode TEXT NOT NULL DEFAULT 'SAAS' CHECK (deployment_mode IN ('SAAS', 'ONPREM_CONNECTED', 'ONPREM_AIRGAPPED')),
    plan_tier TEXT NOT NULL DEFAULT 'GROWTH',
    tally_company_guid TEXT,
    hardware_fingerprint TEXT,
    max_companies INTEGER NOT NULL DEFAULT 2,
    max_active_users INTEGER NOT NULL DEFAULT 25,
    entitlements JSONB NOT NULL DEFAULT '{"ai_enabled": true, "fy_split_enabled": true, "sync_delegation": true}'::jsonb,
    ai_key_mode TEXT NOT NULL DEFAULT 'MANAGED_GATEWAY' CHECK (ai_key_mode IN ('MANAGED_GATEWAY', 'BYO_KEY')),
    neft_reference TEXT,
    neft_verified BOOLEAN NOT NULL DEFAULT FALSE,
    ota_channel TEXT NOT NULL DEFAULT 'STABLE' CHECK (ota_channel IN ('STABLE', 'BETA', 'LOCKED')),
    raw_signed_token TEXT NOT NULL,
    issued_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    grace_period_days INTEGER NOT NULL DEFAULT 14,
    last_verified_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 18. OTP Challenges (Pre-Auth Phone Verification)
CREATE TABLE IF NOT EXISTS otp_challenges (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    phone_e164 TEXT NOT NULL,
    otp_hash TEXT NOT NULL,
    purpose TEXT NOT NULL DEFAULT 'LOGIN' CHECK (purpose IN ('LOGIN', 'DEVICE_REBIND')),
    attempts INTEGER NOT NULL DEFAULT 0,
    expires_at TIMESTAMPTZ NOT NULL,
    consumed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 19. WebAuthn / Passkey Credentials
CREATE TABLE IF NOT EXISTS user_passkeys (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    credential_id TEXT NOT NULL UNIQUE,
    public_key_cbor BYTEA NOT NULL,
    sign_count BIGINT NOT NULL DEFAULT 0,
    label TEXT NOT NULL DEFAULT 'Primary Passkey',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 20. Session & Shift Lifecycle Audit Log (auth_login_logs)
CREATE TABLE IF NOT EXISTS auth_login_logs (
    id BIGSERIAL PRIMARY KEY,
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device_id UUID REFERENCES user_devices(id) ON DELETE SET NULL,
    session_id UUID REFERENCES user_sessions(id) ON DELETE SET NULL,
    action TEXT NOT NULL CHECK (action IN (
        'LOGIN_SUCCESS', 'LOGIN_FAILED', 'DEVICE_BOUND', 'DEVICE_REVOKED',
        'SHIFT_STARTED', 'SHIFT_ENDED', 'LOGOUT_WARNED_WAL', 'LOGOUT_EXPLICIT'
    )),
    pending_wal_count INTEGER NOT NULL DEFAULT 0,
    ip_address TEXT,
    detail TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 21. Territories (City -> Area Mind-Map Hierarchy)
CREATE TABLE IF NOT EXISTS territories (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    city_name TEXT NOT NULL,
    area_name TEXT NOT NULL,
    assigned_rep_id UUID REFERENCES users(id) ON DELETE SET NULL,
    default_van_label TEXT,
    parent_territory_id UUID REFERENCES territories(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, city_name, area_name)
);

-- 22. Delivery Vans & Tally Godowns
CREATE TABLE IF NOT EXISTS vans_godowns (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    van_label TEXT NOT NULL,
    vehicle_number TEXT NOT NULL,
    tally_godown_name TEXT NOT NULL,
    driver_user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    status TEXT NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'MAINTENANCE', 'INACTIVE')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, van_label)
);

-- 23. Planned Beat Routes
CREATE TABLE IF NOT EXISTS routes (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    territory_id UUID REFERENCES territories(id) ON DELETE SET NULL,
    route_name TEXT NOT NULL,
    rep_user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    van_id UUID REFERENCES vans_godowns(id) ON DELETE SET NULL,
    optimization_mode TEXT NOT NULL DEFAULT 'RECENCY_GPS' CHECK (optimization_mode IN ('MANUAL', 'RECENCY_GPS', 'HIGH_DUE_FIRST')),
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, route_name)
);

-- 24. Ordered Route Stops
CREATE TABLE IF NOT EXISTS route_stops (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    route_id UUID NOT NULL REFERENCES routes(id) ON DELETE CASCADE,
    party_id UUID NOT NULL REFERENCES parties(id) ON DELETE CASCADE,
    stop_sequence INTEGER NOT NULL,
    priority_score NUMERIC(6,2) NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (route_id, party_id)
);

-- 25. Deterministic Scheme Slabs (e.g. B10G1)
CREATE TABLE IF NOT EXISTS scheme_slabs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    item_id UUID NOT NULL REFERENCES stock_items(id) ON DELETE CASCADE,
    scheme_code TEXT NOT NULL,
    min_boxes INTEGER NOT NULL,
    free_boxes INTEGER NOT NULL DEFAULT 0,
    discount_pct NUMERIC(5,2) NOT NULL DEFAULT 0,
    valid_from DATE NOT NULL,
    valid_to DATE,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    UNIQUE (company_id, scheme_code)
);

-- 26. Voucher Line Items (FEFO Batch + Deterministic GST Splits)
CREATE TABLE IF NOT EXISTS voucher_lines (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    voucher_id UUID NOT NULL REFERENCES vouchers(id) ON DELETE CASCADE,
    line_no INTEGER NOT NULL,
    item_id UUID NOT NULL REFERENCES stock_items(id) ON DELETE RESTRICT,
    batch_id UUID REFERENCES stock_batches(id) ON DELETE SET NULL,
    boxes INTEGER NOT NULL DEFAULT 0,
    loose_pcs INTEGER NOT NULL DEFAULT 0,
    free_boxes INTEGER NOT NULL DEFAULT 0,
    unit_rate NUMERIC(14,2) NOT NULL,
    gst_rate NUMERIC(5,2) NOT NULL DEFAULT 18.00,
    cgst_amount NUMERIC(14,2) NOT NULL DEFAULT 0,
    sgst_amount NUMERIC(14,2) NOT NULL DEFAULT 0,
    igst_amount NUMERIC(14,2) NOT NULL DEFAULT 0,
    scheme_hint TEXT,
    line_total NUMERIC(14,2) NOT NULL,
    UNIQUE (voucher_id, line_no)
);

-- 27. Sales Invoice IRN Records (24h Cancellation Lock & Credit Note Guard)
CREATE TABLE IF NOT EXISTS invoice_irn_records (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    voucher_id UUID NOT NULL UNIQUE REFERENCES vouchers(id) ON DELETE CASCADE,
    irn_hash TEXT NOT NULL,
    ack_no TEXT,
    status TEXT NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'CANCELLED', 'CREDIT_NOTE_ISSUED')),
    generated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    cancelled_at TIMESTAMPTZ
);

-- 28. Receipt Bill-by-Bill Allocations (Agst Ref Knock-Off)
CREATE TABLE IF NOT EXISTS receipt_allocations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    receipt_voucher_id UUID NOT NULL REFERENCES vouchers(id) ON DELETE CASCADE,
    invoice_voucher_id UUID REFERENCES vouchers(id) ON DELETE SET NULL,
    agst_ref_number TEXT NOT NULL,
    allocated_amount NUMERIC(14,2) NOT NULL,
    payment_mode TEXT NOT NULL DEFAULT 'CASH' CHECK (payment_mode IN ('CASH', 'UPI', 'NEFT', 'CHEQUE')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 29. Field Visits, Geofence Telemetry & Zero-Order Photo Proofs
CREATE TABLE IF NOT EXISTS visit_logs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    party_id UUID NOT NULL REFERENCES parties(id) ON DELETE CASCADE,
    shift_id UUID REFERENCES field_shifts(id) ON DELETE SET NULL,
    geo_lat NUMERIC(9,6) NOT NULL,
    geo_lng NUMERIC(9,6) NOT NULL,
    distance_m INTEGER NOT NULL,
    geofence_passed BOOLEAN NOT NULL,
    outcome TEXT NOT NULL CHECK (outcome IN ('ORDER_TAKEN', 'SHOP_CLOSED', 'STOCK_AVAILABLE', 'OVERDUE_BLOCK', 'GEOFENCE_BLOCKED')),
    photo_object_key TEXT,
    notes TEXT,
    visited_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 30. Delivery Executive Challan POD & Crate Tracking
CREATE TABLE IF NOT EXISTS delivery_pods (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    voucher_id UUID NOT NULL REFERENCES vouchers(id) ON DELETE CASCADE,
    delivery_user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    van_id UUID REFERENCES vans_godowns(id) ON DELETE SET NULL,
    crates_delivered INTEGER NOT NULL DEFAULT 0,
    crates_returned INTEGER NOT NULL DEFAULT 0,
    collection_mode TEXT CHECK (collection_mode IN ('CASH', 'UPI', 'CREDIT', 'NONE')),
    collected_amount NUMERIC(14,2) NOT NULL DEFAULT 0,
    pod_photo_key TEXT,
    app_sync_txn_id TEXT NOT NULL,
    captured_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, app_sync_txn_id)
);

-- 31. Van End-of-Day Handover Settlements
CREATE TABLE IF NOT EXISTS van_eod_settlements (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    van_id UUID NOT NULL REFERENCES vans_godowns(id) ON DELETE CASCADE,
    delivery_user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    settlement_date DATE NOT NULL,
    unsold_return_boxes NUMERIC(12,2) NOT NULL DEFAULT 0,
    cash_collected NUMERIC(14,2) NOT NULL DEFAULT 0,
    upi_settled NUMERIC(14,2) NOT NULL DEFAULT 0,
    variance_remarks TEXT,
    stock_journal_voucher_id UUID REFERENCES vouchers(id) ON DELETE SET NULL,
    app_sync_txn_id TEXT NOT NULL,
    settled_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, app_sync_txn_id)
);

-- 32. Field Rep Expenses & Approvals
CREATE TABLE IF NOT EXISTS field_expenses (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expense_date DATE NOT NULL DEFAULT CURRENT_DATE,
    category TEXT NOT NULL DEFAULT 'PETROL',
    amount NUMERIC(12,2) NOT NULL,
    distance_km NUMERIC(8,2),
    notes TEXT,
    receipt_object_key TEXT,
    approval_state TEXT NOT NULL DEFAULT 'PENDING_APPROVAL' CHECK (approval_state IN ('PENDING_APPROVAL', 'APPROVED', 'HOLD', 'REJECTED')),
    reviewed_by UUID REFERENCES users(id) ON DELETE SET NULL,
    reviewed_at TIMESTAMPTZ,
    app_sync_txn_id TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, app_sync_txn_id)
);

-- 33. AI Draft Proposals (KYC, Stock Item, Route, Growth Nudges)
CREATE TABLE IF NOT EXISTS ai_draft_proposals (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    proposal_type TEXT NOT NULL CHECK (proposal_type IN ('KYC_PARTY', 'STOCK_ITEM', 'ROUTE_SEQUENCE', 'REORDER_NUDGE', 'SCHEME_NUDGE', 'ALIAS_FIX', 'CHART_SPEC')),
    workflow_state TEXT NOT NULL DEFAULT 'DRAFT' CHECK (workflow_state IN ('DRAFT', 'PENDING_APPROVAL', 'COMMITTED', 'QUARANTINED')),
    source_prompt TEXT NOT NULL,
    confidence_score NUMERIC(4,3) NOT NULL DEFAULT 0.850,
    ambiguity_flag BOOLEAN NOT NULL DEFAULT FALSE,
    referenced_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    rule_reason_codes JSONB NOT NULL DEFAULT '[]'::jsonb,
    proposed_payload JSONB NOT NULL,
    approved_by UUID REFERENCES users(id) ON DELETE SET NULL,
    approved_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 34. AI Usage & Credit Consumption Ledger
CREATE TABLE IF NOT EXISTS ai_usage_ledger (
    id BIGSERIAL PRIMARY KEY,
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    operation_type TEXT NOT NULL,
    model_id TEXT NOT NULL,
    credits_used INTEGER NOT NULL DEFAULT 1,
    balance_after INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 35. Pinned Analytics & AI Charts on Dashboards
CREATE TABLE IF NOT EXISTS pinned_analytics_cards (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id UUID REFERENCES users(id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    chart_type TEXT NOT NULL CHECK (chart_type IN ('BAR', 'LINE', 'DONUT', 'KPI')),
    query_spec JSONB NOT NULL,
    summary_text TEXT,
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Helpful Indexes for Dated Filters & Sync Lookups
CREATE INDEX IF NOT EXISTS idx_vouchers_company_date ON vouchers (company_id, voucher_date DESC);
CREATE INDEX IF NOT EXISTS idx_vouchers_company_sync_status ON vouchers (company_id, sync_status);
CREATE INDEX IF NOT EXISTS idx_parties_company_recency ON parties (company_id, days_since_order DESC);
CREATE INDEX IF NOT EXISTS idx_audit_events_company_created ON audit_events (company_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_otp_challenges_phone ON otp_challenges (phone_e164, created_at DESC);

-- Enable & Enforce RLS on user_devices + all 20 new tenant-scoped tables (33 RLS tables total; companies & otp_challenges remain global/pre-auth lookup)
ALTER TABLE user_devices ENABLE ROW LEVEL SECURITY;

DO $$
DECLARE
    tbl TEXT;
BEGIN
    FOREACH tbl IN ARRAY ARRAY[
        'user_devices',
        'company_policies', 'company_fy_splits', 'tenant_licenses', 'user_passkeys', 'auth_login_logs',
        'territories', 'vans_godowns', 'routes', 'route_stops', 'scheme_slabs',
        'voucher_lines', 'invoice_irn_records', 'receipt_allocations', 'visit_logs',
        'delivery_pods', 'van_eod_settlements', 'field_expenses',
        'ai_draft_proposals', 'ai_usage_ledger', 'pinned_analytics_cards'
    ]
    LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY;', tbl);
        EXECUTE format('DROP POLICY IF EXISTS tenant_isolation_%I ON %I;', tbl, tbl);
        EXECUTE format(
            'CREATE POLICY tenant_isolation_%I ON %I USING (company_id = NULLIF(current_setting(''app.current_company_id'', true), '''')::uuid);',
            tbl, tbl
        );
    END LOOP;
END
$$;

-- Create a non-superuser application role so PostgreSQL RLS is strictly enforced in app connections & tests
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'quicksilver_app') THEN
        CREATE ROLE quicksilver_app LOGIN PASSWORD 'quicksilver_dev_pw' NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS;
    END IF;
END
$$;

GRANT USAGE ON SCHEMA public TO quicksilver_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO quicksilver_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO quicksilver_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO quicksilver_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO quicksilver_app;
