-- Invoices, payments, credit notes and stock read from Tally.

ALTER TABLE vouchers DROP CONSTRAINT IF EXISTS vouchers_voucher_type_check;
ALTER TABLE vouchers ADD CONSTRAINT vouchers_voucher_type_check
    CHECK (voucher_type IN ('SALES_ORDER', 'SALES_INVOICE', 'RECEIPT', 'DELIVERY_NOTE', 'VAN_EOD', 'CREDIT_NOTE'));

ALTER TABLE company_policies ADD COLUMN IF NOT EXISTS credit_note_tally_type TEXT NOT NULL DEFAULT 'Credit Note';

-- Stock as Tally last reported it, in base units. Empty until Tally sends it.
ALTER TABLE stock_items
    ADD COLUMN IF NOT EXISTS tally_stock NUMERIC(16,4),
    ADD COLUMN IF NOT EXISTS tally_stock_at TIMESTAMPTZ;

-- What can still be sold, in base units: Tally's stock, less orders not billed
-- yet (of the last 30 days: older ones are taken to be settled in Tally), less
-- OrderBeat invoices Tally's figure does not include yet. NULL when Tally has
-- not reported the item.
CREATE OR REPLACE FUNCTION item_available(want UUID) RETURNS NUMERIC LANGUAGE sql STABLE AS $$
    SELECT si.tally_stock
      - COALESCE((
        SELECT SUM(GREATEST(0, vl.qty_base + COALESCE(vl.free_qty_base, 0) - COALESCE((
            SELECT SUM(il.qty_base + COALESCE(il.free_qty_base, 0)) FROM voucher_lines il JOIN vouchers iv ON iv.id = il.voucher_id
            WHERE il.order_line_id = vl.id AND iv.workflow_state <> 'CANCELLED'), 0)))
        FROM voucher_lines vl JOIN vouchers v ON v.id = vl.voucher_id
        WHERE vl.item_id = si.id AND v.voucher_type = 'SALES_ORDER' AND v.workflow_state = 'COMMITTED'
          AND NOT v.billing_closed AND v.voucher_date >= CURRENT_DATE - 30), 0)
      - COALESCE((
        SELECT SUM(vl.qty_base + COALESCE(vl.free_qty_base, 0))
        FROM voucher_lines vl JOIN vouchers v ON v.id = vl.voucher_id
        WHERE vl.item_id = si.id AND v.voucher_type = 'SALES_INVOICE' AND v.workflow_state = 'COMMITTED'
          AND (v.sync_status <> 'SYNCED' OR (v.app_sync_txn_id LIKE 'inv-%' AND v.updated_at > si.tally_stock_at))), 0)
    FROM stock_items si WHERE si.id = want AND si.tally_stock IS NOT NULL
$$;
CREATE INDEX IF NOT EXISTS idx_voucher_lines_item ON voucher_lines (item_id);
