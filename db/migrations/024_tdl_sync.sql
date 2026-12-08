-- Full sync through the TallyPrime add-on (.tcp), for Tally hosted in the cloud
-- where the LAN agent cannot be installed. The add-on runs inside Tally and
-- calls OrderBeat over HTTPS; see backend/internal/httpapi/tdl_sync.go.

-- One row per Tally company running the add-on: what it last reported.
CREATE TABLE IF NOT EXISTS tdl_clients (
    company_id UUID PRIMARY KEY REFERENCES companies(id) ON DELETE CASCADE,
    tdl_version TEXT NOT NULL DEFAULT '',
    tally_company TEXT NOT NULL DEFAULT '',
    tally_company_guid TEXT NOT NULL DEFAULT '',
    last_alter_id BIGINT NOT NULL DEFAULT 0,
    config_version TEXT NOT NULL DEFAULT '',
    blocked_reason TEXT NOT NULL DEFAULT '',
    required_version TEXT NOT NULL DEFAULT '',
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Settings the add-on pulls; any change here changes the config version.
CREATE TABLE IF NOT EXISTS tdl_settings (
    company_id UUID PRIMARY KEY REFERENCES companies(id) ON DELETE CASCADE,
    auto_sync BOOLEAN NOT NULL DEFAULT TRUE,
    interval_minutes INT NOT NULL DEFAULT 5 CHECK (interval_minutes BETWEEN 1 AND 1440),
    push_to_tally BOOLEAN NOT NULL DEFAULT TRUE,
    pull_from_tally BOOLEAN NOT NULL DEFAULT TRUE,
    order_voucher_type TEXT NOT NULL DEFAULT 'Sales Order',
    receipt_voucher_type TEXT NOT NULL DEFAULT 'Receipt',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- One row per sync run. plan holds the work handed out, so the add-on can
-- fetch it in pieces (units, masters, vouchers, lines) without nested JSON.
CREATE TABLE IF NOT EXISTS tdl_sync_runs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    trigger TEXT NOT NULL DEFAULT 'TIMER',          -- TIMER | MANUAL
    tdl_version TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'RUNNING',          -- RUNNING | OK | PARTIAL | FAILED | ABANDONED
    plan JSONB NOT NULL DEFAULT '{}'::jsonb,
    ok_count INT NOT NULL DEFAULT 0,
    failed_count INT NOT NULL DEFAULT 0,
    inbound_count INT NOT NULL DEFAULT 0,
    message TEXT NOT NULL DEFAULT '',
    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS tdl_sync_runs_recent ON tdl_sync_runs (company_id, started_at DESC);

-- One row per record the add-on handled, with Tally's answer.
CREATE TABLE IF NOT EXISTS tdl_sync_events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    run_id UUID NOT NULL REFERENCES tdl_sync_runs(id) ON DELETE CASCADE,
    kind TEXT NOT NULL,          -- UNIT | STOCK_GROUP | LEDGER | STOCK_ITEM | VOUCHER | INBOUND
    ref TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL,        -- SYNCED | FAILED | SKIPPED
    error TEXT NOT NULL DEFAULT '',
    at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS tdl_sync_events_run ON tdl_sync_events (run_id, at);

DO $$
DECLARE tbl TEXT;
BEGIN
    FOREACH tbl IN ARRAY ARRAY['tdl_clients', 'tdl_settings', 'tdl_sync_runs', 'tdl_sync_events'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', tbl);
        EXECUTE format('DROP POLICY IF EXISTS tenant_isolation_%I ON %I', tbl, tbl);
        EXECUTE format('CREATE POLICY tenant_isolation_%I ON %I USING (company_id = NULLIF(current_setting(''app.current_company_id'', true), '''')::uuid)', tbl, tbl);
        EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO orderbeat_app', tbl);
    END LOOP;
END
$$;
