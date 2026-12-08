-- Two-way editing of customers and items (roadmap item 4).
-- tally_baseline holds the synced fields as both sides last agreed on them.
-- A change is detected per field by comparing each side with the baseline:
--   changed only in OrderBeat -> sent to Tally (app_changed_fields)
--   changed only in Tally     -> taken into OrderBeat
--   changed on both sides     -> money/tax fields go to the Sync Center
--                                (status NEEDS_REVIEW); other fields keep the
--                                OrderBeat edit, which is the latest.
-- GPS, beat, city/area stay in OrderBeat only and are never compared.

ALTER TABLE parties
    ADD COLUMN IF NOT EXISTS tally_name TEXT,
    ADD COLUMN IF NOT EXISTS tally_baseline JSONB,
    ADD COLUMN IF NOT EXISTS app_changed_fields TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS app_changed_at TIMESTAMPTZ;

ALTER TABLE stock_items
    ADD COLUMN IF NOT EXISTS tally_name TEXT,
    ADD COLUMN IF NOT EXISTS tally_baseline JSONB,
    ADD COLUMN IF NOT EXISTS app_changed_fields TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS app_changed_at TIMESTAMPTZ;

ALTER TABLE parties DROP CONSTRAINT IF EXISTS parties_tally_status_chk;
ALTER TABLE parties ADD CONSTRAINT parties_tally_status_chk
    CHECK (tally_status IN ('IN_TALLY', 'PENDING_TALLY', 'NEEDS_APPROVAL', 'FAILED', 'NEEDS_REVIEW'));
ALTER TABLE stock_items DROP CONSTRAINT IF EXISTS stock_items_tally_status_chk;
ALTER TABLE stock_items ADD CONSTRAINT stock_items_tally_status_chk
    CHECK (tally_status IN ('IN_TALLY', 'PENDING_TALLY', 'NEEDS_APPROVAL', 'FAILED', 'NEEDS_REVIEW'));

-- Field-level conflicts on masters live in the same Sync Center table as vouchers.
ALTER TABLE sync_conflicts
    ADD COLUMN IF NOT EXISTS entity_type TEXT,      -- PARTY | ITEM (NULL for vouchers)
    ADD COLUMN IF NOT EXISTS entity_id UUID,
    ADD COLUMN IF NOT EXISTS field_name TEXT;
CREATE INDEX IF NOT EXISTS idx_sync_conflicts_entity ON sync_conflicts (entity_id) WHERE entity_id IS NOT NULL;

-- Records already in Tally: today's values are the agreed baseline.
UPDATE parties SET
    tally_name = COALESCE(tally_name, name),
    tally_baseline = COALESCE(tally_baseline, jsonb_build_object(
        'name', name, 'ledger_group', ledger_group, 'phone', COALESCE(phone, ''),
        'gstin', COALESCE(gstin, ''), 'credit_limit', to_char(credit_limit, 'FM9999999999990.00')))
WHERE tally_status = 'IN_TALLY';
UPDATE stock_items SET
    tally_name = COALESCE(tally_name, name),
    tally_baseline = COALESCE(tally_baseline, jsonb_build_object(
        'name', name, 'stock_group', stock_group, 'hsn_code', COALESCE(hsn_code, ''),
        'gst_rate', to_char(gst_rate, 'FM990.00'), 'wholesale_rate', to_char(wholesale_rate, 'FM9999999999990.00')))
WHERE tally_status = 'IN_TALLY';
