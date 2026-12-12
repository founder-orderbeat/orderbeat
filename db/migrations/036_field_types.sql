-- Tally's own fields offered to switch on (read only), and types and
-- "required" for a company's own customer and item fields.
ALTER TABLE tally_fields ADD COLUMN IF NOT EXISTS native BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE tally_fields ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'TEXT' CHECK (kind IN ('TEXT', 'NUMBER', 'DATE', 'YESNO', 'LIST'));
ALTER TABLE tally_fields ADD COLUMN IF NOT EXISTS options JSONB NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE tally_fields ADD COLUMN IF NOT EXISTS required BOOLEAN NOT NULL DEFAULT FALSE;

-- Order fields on each order line, and on payments.
ALTER TABLE order_fields ADD COLUMN IF NOT EXISTS applies_to TEXT NOT NULL DEFAULT 'ORDER' CHECK (applies_to IN ('ORDER', 'LINE', 'PAYMENT'));
ALTER TABLE voucher_lines ADD COLUMN IF NOT EXISTS extra_fields JSONB NOT NULL DEFAULT '{}'::jsonb;
