-- Sequential voucher numbering per company, voucher prefix and Indian financial
-- year (April to March), e.g. SO/26-27/00042. Replaces random suffixes.
CREATE TABLE IF NOT EXISTS voucher_series (
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    prefix TEXT NOT NULL,
    fy TEXT NOT NULL,
    last_no INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (company_id, prefix, fy)
);

ALTER TABLE voucher_series ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_voucher_series ON voucher_series;
CREATE POLICY tenant_isolation_voucher_series ON voucher_series
    USING (company_id = NULLIF(current_setting('app.current_company_id', true), '')::uuid);
GRANT SELECT, INSERT, UPDATE, DELETE ON voucher_series TO orderbeat_app;

-- Fingerprint of the request that created a voucher, so a retried request with the
-- same Idempotency-Key but different content is rejected instead of silently replayed.
ALTER TABLE vouchers ADD COLUMN IF NOT EXISTS request_hash TEXT;
