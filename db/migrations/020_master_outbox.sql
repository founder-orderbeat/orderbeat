-- Customers and items created in OrderBeat are created in Tally by the LAN agent
-- before any order that uses them. tally_status tracks where each master stands:
--   IN_TALLY        exists in Tally (imported from Tally, or created and confirmed)
--   PENDING_TALLY   created in OrderBeat, waiting for the agent to create it in Tally
--   NEEDS_APPROVAL  created by a rep; an admin/manager must approve before it goes to Tally
--   FAILED          Tally refused it; tally_error says why (fix and retry from the UI)
-- Orders that use a master not IN_TALLY stay in the outbox until it is.

ALTER TABLE parties
    ADD COLUMN IF NOT EXISTS tally_guid TEXT,
    ADD COLUMN IF NOT EXISTS tally_status TEXT NOT NULL DEFAULT 'IN_TALLY',
    ADD COLUMN IF NOT EXISTS tally_error TEXT,
    ADD COLUMN IF NOT EXISTS created_by UUID REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE stock_items
    ADD COLUMN IF NOT EXISTS tally_guid TEXT,
    ADD COLUMN IF NOT EXISTS tally_status TEXT NOT NULL DEFAULT 'IN_TALLY',
    ADD COLUMN IF NOT EXISTS tally_error TEXT;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'parties_tally_status_chk') THEN
        ALTER TABLE parties ADD CONSTRAINT parties_tally_status_chk
            CHECK (tally_status IN ('IN_TALLY', 'PENDING_TALLY', 'NEEDS_APPROVAL', 'FAILED'));
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'stock_items_tally_status_chk') THEN
        ALTER TABLE stock_items ADD CONSTRAINT stock_items_tally_status_chk
            CHECK (tally_status IN ('IN_TALLY', 'PENDING_TALLY', 'NEEDS_APPROVAL', 'FAILED'));
    END IF;
END
$$;

CREATE INDEX IF NOT EXISTS idx_parties_tally_pending ON parties (company_id) WHERE tally_status <> 'IN_TALLY';
CREATE INDEX IF NOT EXISTS idx_stock_items_tally_pending ON stock_items (company_id) WHERE tally_status <> 'IN_TALLY';
CREATE INDEX IF NOT EXISTS idx_parties_lower_name ON parties (company_id, lower(name));
CREATE INDEX IF NOT EXISTS idx_stock_items_lower_name ON stock_items (company_id, lower(name));

-- Admins can require approval before rep-created customers reach Tally.
ALTER TABLE company_policies
    ADD COLUMN IF NOT EXISTS require_customer_approval BOOLEAN NOT NULL DEFAULT FALSE;

-- Customers created in the app before this release never reached Tally (their
-- orders failed with MISSING_MASTER). App-created codes start with PTY-; queue
-- them. If one already exists in Tally the agent links it instead of duplicating.
UPDATE parties SET tally_status = 'PENDING_TALLY'
WHERE party_code LIKE 'PTY-%' AND tally_guid IS NULL AND tally_status = 'IN_TALLY';
