-- Migration 008: Platform Support role & Consent-Gated Tenant Access Requests

BEGIN;

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_role_check;
ALTER TABLE users ADD CONSTRAINT users_role_check
    CHECK (role IN ('SUPER_ADMIN', 'PLATFORM_SUPPORT', 'FIELD_REP', 'DELIVERY_EXEC', 'SALES_MGR', 'ACCOUNTANT', 'WAREHOUSE', 'ADMIN'));

CREATE TABLE IF NOT EXISTS support_access_requests (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    support_user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    support_user_name TEXT NOT NULL,
    reason TEXT NOT NULL,
    access_scope TEXT NOT NULL DEFAULT 'VIEW_AND_SYNC' CHECK (access_scope IN ('VIEW_AND_SYNC', 'FULL_ADMIN')),
    duration_hours INTEGER NOT NULL DEFAULT 2,
    status TEXT NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'APPROVED', 'DENIED', 'REVOKED')),
    reviewed_by UUID REFERENCES users(id) ON DELETE SET NULL,
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_support_access_company_status
    ON support_access_requests (company_id, status, created_at DESC);

SELECT set_config('app.current_company_id', '00000000-0000-0000-0000-0000000000ff', true);

INSERT INTO users (id, company_id, full_name, phone_e164, role, can_manage_sync, status)
VALUES (
    '00000000-0000-0000-0000-0000000000fd',
    '00000000-0000-0000-0000-0000000000ff',
    'Neha Verma (Support)',
    '+91-90000-00002',
    'PLATFORM_SUPPORT',
    TRUE,
    'ACTIVE'
)
ON CONFLICT (id) DO NOTHING;

COMMIT;
