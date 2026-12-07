CREATE TABLE IF NOT EXISTS sales_targets (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    period_month TEXT NOT NULL,
    revenue_target NUMERIC(14,2) NOT NULL DEFAULT 0,
    order_count_target INTEGER NOT NULL DEFAULT 0,
    outlet_visit_target INTEGER NOT NULL DEFAULT 0,
    created_by UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, user_id, period_month)
);

CREATE INDEX IF NOT EXISTS idx_sales_targets_company_month ON sales_targets(company_id, period_month);

CREATE TABLE IF NOT EXISTS pjp_requests (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    route_id UUID REFERENCES routes(id) ON DELETE SET NULL,
    journey_date DATE NOT NULL,
    planned_area TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'APPROVED', 'REJECTED')),
    decided_by UUID,
    decision_note TEXT NOT NULL DEFAULT '',
    decided_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_pjp_requests_company_date ON pjp_requests(company_id, journey_date DESC);

ALTER TABLE field_shifts ADD COLUMN IF NOT EXISTS last_lat NUMERIC(9,6);
ALTER TABLE field_shifts ADD COLUMN IF NOT EXISTS last_lng NUMERIC(9,6);
ALTER TABLE field_shifts ADD COLUMN IF NOT EXISTS last_ping_at TIMESTAMPTZ;
ALTER TABLE field_shifts ADD COLUMN IF NOT EXISTS gps_enabled BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE field_shifts ADD COLUMN IF NOT EXISTS mock_location_detected BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE field_shifts ADD COLUMN IF NOT EXISTS battery_pct INTEGER;
ALTER TABLE field_shifts ADD COLUMN IF NOT EXISTS app_version TEXT NOT NULL DEFAULT '';
ALTER TABLE field_shifts ADD COLUMN IF NOT EXISTS compliance_issue TEXT NOT NULL DEFAULT '';

ALTER TABLE parties ADD COLUMN IF NOT EXISTS geo_lat NUMERIC(9,6);
ALTER TABLE parties ADD COLUMN IF NOT EXISTS geo_lng NUMERIC(9,6);

-- Enable RLS on new tenant tables
ALTER TABLE sales_targets ENABLE ROW LEVEL SECURITY;
ALTER TABLE pjp_requests ENABLE ROW LEVEL SECURITY;

DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE tablename = 'sales_targets' AND policyname = 'tenant_isolation_sales_targets') THEN
    CREATE POLICY tenant_isolation_sales_targets ON sales_targets
      USING (company_id = current_setting('app.current_company_id', true)::uuid)
      WITH CHECK (company_id = current_setting('app.current_company_id', true)::uuid);
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE tablename = 'pjp_requests' AND policyname = 'tenant_isolation_pjp_requests') THEN
    CREATE POLICY tenant_isolation_pjp_requests ON pjp_requests
      USING (company_id = current_setting('app.current_company_id', true)::uuid)
      WITH CHECK (company_id = current_setting('app.current_company_id', true)::uuid);
  END IF;
END $$;
