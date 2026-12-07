ALTER TABLE users DROP CONSTRAINT IF EXISTS users_role_check;
ALTER TABLE users ADD CONSTRAINT users_role_check
    CHECK (role IN ('SUPER_ADMIN', 'PLATFORM_ADMIN', 'PLATFORM_SUPPORT', 'PLATFORM_SALES', 'FIELD_REP', 'DELIVERY_EXEC', 'SALES_MGR', 'ACCOUNTANT', 'WAREHOUSE', 'ADMIN'));

CREATE TABLE IF NOT EXISTS license_extension_requests (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    requested_by_user_id UUID NOT NULL,
    requested_by_name TEXT NOT NULL DEFAULT '',
    requested_by_role TEXT NOT NULL DEFAULT '',
    request_type TEXT NOT NULL DEFAULT 'RENEWAL' CHECK (request_type IN ('RENEWAL', 'TRIAL_EXTENSION')),
    days INT NOT NULL CHECK (days >= 1 AND days <= 1095),
    reason TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'APPROVED', 'REJECTED', 'APPLIED')),
    decided_by_user_id UUID,
    decided_by_name TEXT NOT NULL DEFAULT '',
    decision_note TEXT NOT NULL DEFAULT '',
    applied_expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    decided_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_license_ext_req_status ON license_extension_requests(status, created_at DESC);

-- Seed 2nd Super Admin & Platform Admin on QS-PLATFORM
INSERT INTO users (id, company_id, full_name, phone_e164, role, can_manage_sync, status)
VALUES
    (gen_random_uuid(), '00000000-0000-0000-0000-0000000000ff', 'Co-Founder (Super Admin 2)', '+91-90000-00004', 'SUPER_ADMIN', FALSE, 'ACTIVE'),
    (gen_random_uuid(), '00000000-0000-0000-0000-0000000000ff', 'Vikram Mehta (Platform Admin)', '+91-90000-00005', 'PLATFORM_ADMIN', FALSE, 'ACTIVE')
ON CONFLICT (company_id, phone_e164) DO UPDATE SET
    role = EXCLUDED.role,
    full_name = EXCLUDED.full_name,
    status = 'ACTIVE';
