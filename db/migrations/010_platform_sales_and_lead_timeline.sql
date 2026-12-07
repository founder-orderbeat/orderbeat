ALTER TABLE users DROP CONSTRAINT IF EXISTS users_role_check;
ALTER TABLE users ADD CONSTRAINT users_role_check
    CHECK (role IN ('SUPER_ADMIN', 'PLATFORM_SUPPORT', 'PLATFORM_SALES', 'FIELD_REP', 'DELIVERY_EXEC', 'SALES_MGR', 'ACCOUNTANT', 'WAREHOUSE', 'ADMIN'));

ALTER TABLE demo_requests DROP CONSTRAINT IF EXISTS demo_requests_status_check;
ALTER TABLE demo_requests ADD CONSTRAINT demo_requests_status_check
    CHECK (status IN ('NEW', 'CONTACTED', 'DEMO_SCHEDULED', 'DEMO_DONE', 'PILOT_TRIAL', 'WON', 'LOST', 'SCHEDULED', 'CLOSED'));

ALTER TABLE demo_requests ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'WEBSITE';
ALTER TABLE demo_requests ADD COLUMN IF NOT EXISTS assigned_to TEXT NOT NULL DEFAULT '';
ALTER TABLE demo_requests ADD COLUMN IF NOT EXISTS next_follow_up TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS demo_lead_activities (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    lead_id UUID NOT NULL REFERENCES demo_requests(id) ON DELETE CASCADE,
    actor_user_id UUID,
    actor_name TEXT NOT NULL DEFAULT '',
    activity_type TEXT NOT NULL DEFAULT 'NOTE',
    stage_from TEXT NOT NULL DEFAULT '',
    stage_to TEXT NOT NULL DEFAULT '',
    note TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_demo_lead_activities_lead ON demo_lead_activities(lead_id, created_at DESC);

-- Seed a Platform Sales user on the QS-PLATFORM control-plane tenant
INSERT INTO users (id, company_id, full_name, phone_e164, role, can_manage_sync, status)
VALUES (
    '00000000-0000-0000-0000-0000000000fe',
    '00000000-0000-0000-0000-0000000000ff',
    'Rohan Kapoor (Sales)',
    '+91-90000-00003',
    'PLATFORM_SALES',
    FALSE,
    'ACTIVE'
)
ON CONFLICT (company_id, phone_e164) DO UPDATE SET role = 'PLATFORM_SALES', full_name = 'Rohan Kapoor (Sales)', status = 'ACTIVE';
