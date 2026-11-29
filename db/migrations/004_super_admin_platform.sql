-- Migration 004: Platform Super Admin role & Quicksilver Platform HQ workspace

BEGIN;

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_role_check;
ALTER TABLE users ADD CONSTRAINT users_role_check
    CHECK (role IN ('SUPER_ADMIN', 'FIELD_REP', 'DELIVERY_EXEC', 'SALES_MGR', 'ACCOUNTANT', 'WAREHOUSE', 'ADMIN'));

INSERT INTO companies (
    id, code, workspace_code, legal_name, fy_label, state_code,
    retailer_portal_enabled, ai_credit_balance, license_status
) VALUES (
    '00000000-0000-0000-0000-0000000000ff',
    'QS-PLATFORM',
    'QS-PLATFORM',
    'Quicksilver Platform HQ',
    'FY 2026-27',
    '29',
    TRUE,
    999999,
    'ACTIVE'
)
ON CONFLICT (id) DO NOTHING;

SELECT set_config('app.current_company_id', '00000000-0000-0000-0000-0000000000ff', true);

INSERT INTO company_policies (company_id)
VALUES ('00000000-0000-0000-0000-0000000000ff')
ON CONFLICT (company_id) DO NOTHING;

INSERT INTO users (id, company_id, full_name, phone_e164, role, can_manage_sync, status)
VALUES (
    '00000000-0000-0000-0000-0000000000fe',
    '00000000-0000-0000-0000-0000000000ff',
    'Quicksilver Platform Owner',
    '+91-90000-00001',
    'SUPER_ADMIN',
    TRUE,
    'ACTIVE'
)
ON CONFLICT (id) DO NOTHING;

COMMIT;
