-- OrderBeat — Production Schema Normalization
-- Promotes JSONB extension fields on company_policies into dedicated typed columns.

ALTER TABLE company_policies
    ADD COLUMN IF NOT EXISTS voucher_mappings JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS included_groups JSONB NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS bound_companies JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS tally_sync_license JSONB NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS branding JSONB NOT NULL DEFAULT '{}'::jsonb;

-- Backfill from ledger_mappings if previously stored there
UPDATE company_policies
SET
    voucher_mappings   = COALESCE(ledger_mappings->'_voucher_mappings', voucher_mappings),
    included_groups    = COALESCE(ledger_mappings->'_included_groups', included_groups),
    bound_companies    = COALESCE(ledger_mappings->'_bound_companies', bound_companies),
    tally_sync_license = COALESCE(ledger_mappings->'_tally_sync_license', tally_sync_license),
    branding           = COALESCE(ledger_mappings->'_branding', branding)
WHERE ledger_mappings ?| ARRAY['_voucher_mappings','_included_groups','_bound_companies','_tally_sync_license','_branding'];
