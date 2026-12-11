-- Where a company's sales invoices are made: in Tally (default) or in OrderBeat.
-- Allowed values live in invoicing.go, so a new one needs no migration.
ALTER TABLE company_policies
    ADD COLUMN IF NOT EXISTS invoice_place TEXT NOT NULL DEFAULT 'TALLY',
    ADD COLUMN IF NOT EXISTS invoice_place_since TIMESTAMPTZ,              -- orders older than this may already be billed in Tally
    ADD COLUMN IF NOT EXISTS invoice_prefix TEXT NOT NULL DEFAULT 'OB',    -- OB/26-27/00001
    ADD COLUMN IF NOT EXISTS invoice_tally_type TEXT NOT NULL DEFAULT 'OrderBeat Sales',
    ADD COLUMN IF NOT EXISTS direct_invoice BOOLEAN NOT NULL DEFAULT FALSE; -- reps may bill on the spot

-- An invoice made in OrderBeat bills an order; its lines bill the order's lines.
ALTER TABLE vouchers
    ADD COLUMN IF NOT EXISTS order_id UUID REFERENCES vouchers(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS billing_closed BOOLEAN NOT NULL DEFAULT FALSE; -- nothing more will be billed here
ALTER TABLE voucher_lines
    ADD COLUMN IF NOT EXISTS order_line_id UUID REFERENCES voucher_lines(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_vouchers_order ON vouchers (order_id) WHERE order_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_voucher_lines_order_line ON voucher_lines (order_line_id) WHERE order_line_id IS NOT NULL;
