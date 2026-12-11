-- Order fields that go to or come from a custom field on Tally's vouchers.
ALTER TABLE order_fields ADD COLUMN IF NOT EXISTS tally_name TEXT NOT NULL DEFAULT '';
ALTER TABLE order_fields ADD COLUMN IF NOT EXISTS tally_mode TEXT NOT NULL DEFAULT 'OFF' CHECK (tally_mode IN ('OFF', 'FROM_TALLY', 'TO_TALLY', 'BOTH'));
-- Custom fields found on Tally's vouchers.
ALTER TABLE tally_fields DROP CONSTRAINT IF EXISTS tally_fields_entity_check;
ALTER TABLE tally_fields ADD CONSTRAINT tally_fields_entity_check CHECK (entity IN ('CUSTOMER', 'ITEM', 'ORDER'));
