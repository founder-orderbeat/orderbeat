-- Extra fields a company adds to its orders (Order Fields page).
-- See backend/internal/httpapi/order_fields.go.
CREATE TABLE IF NOT EXISTS order_fields (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    label TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT 'TEXT' CHECK (kind IN ('TEXT', 'NUMBER', 'DATE', 'YESNO', 'LIST')),
    options JSONB NOT NULL DEFAULT '[]'::jsonb,
    required BOOLEAN NOT NULL DEFAULT FALSE,
    office_only BOOLEAN NOT NULL DEFAULT FALSE,   -- salespeople do not see or fill it
    on_print BOOLEAN NOT NULL DEFAULT TRUE,
    rule_op TEXT NOT NULL DEFAULT '' CHECK (rule_op IN ('', 'IS', 'ABOVE')),
    rule_value TEXT NOT NULL DEFAULT '',
    rule_action TEXT NOT NULL DEFAULT 'APPROVAL' CHECK (rule_action IN ('APPROVAL', 'BLOCK')),
    sort_order INT NOT NULL DEFAULT 0,
    archived BOOLEAN NOT NULL DEFAULT FALSE,      -- removed: old orders still show it
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_order_fields_company ON order_fields (company_id);
ALTER TABLE order_fields ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_order_fields ON order_fields;
CREATE POLICY tenant_isolation_order_fields ON order_fields USING (company_id = NULLIF(current_setting('app.current_company_id', true), '')::uuid);
GRANT SELECT, INSERT, UPDATE, DELETE ON order_fields TO orderbeat_app;
DO $$
BEGIN
    IF (SELECT o.rolname FROM pg_class c JOIN pg_roles o ON o.oid = c.relowner WHERE c.oid = 'order_fields'::regclass) = 'orderbeat_app' THEN
        ALTER TABLE order_fields FORCE ROW LEVEL SECURITY;
    END IF;
END
$$;

-- Values, by order_fields.id.
ALTER TABLE vouchers ADD COLUMN IF NOT EXISTS extra_fields JSONB NOT NULL DEFAULT '{}'::jsonb;
