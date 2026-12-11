-- 027: fields people asked for on customers, items, orders and payments.
-- Customers: postal address and PIN (Tally ledgers, GST invoices, e-way bills),
-- contact person, a second phone, email and PAN.
ALTER TABLE parties
    ADD COLUMN IF NOT EXISTS address_line1 TEXT,
    ADD COLUMN IF NOT EXISTS address_line2 TEXT,
    ADD COLUMN IF NOT EXISTS pincode TEXT,
    ADD COLUMN IF NOT EXISTS contact_person TEXT,
    ADD COLUMN IF NOT EXISTS alt_phone TEXT,
    ADD COLUMN IF NOT EXISTS email TEXT,
    ADD COLUMN IF NOT EXISTS pan TEXT,
    -- GST registration: REGULAR, COMPOSITION (has a GSTIN, cannot claim input
    -- credit) or UNREGISTERED. Sent to the Tally ledger.
    ADD COLUMN IF NOT EXISTS gst_registration_type TEXT;
UPDATE parties SET gst_registration_type = CASE WHEN COALESCE(gstin,'') <> '' THEN 'REGULAR' ELSE 'UNREGISTERED' END
WHERE gst_registration_type IS NULL;

-- Items: MRP printed on the pack, barcode, brand, and the stock level (in the
-- rate unit, usually boxes) below which to reorder. cost_rate already exists.
ALTER TABLE stock_items
    ADD COLUMN IF NOT EXISTS mrp NUMERIC(14,2),
    ADD COLUMN IF NOT EXISTS barcode TEXT,
    ADD COLUMN IF NOT EXISTS brand TEXT,
    ADD COLUMN IF NOT EXISTS reorder_level NUMERIC(14,2);
CREATE INDEX IF NOT EXISTS idx_stock_items_barcode ON stock_items (company_id, barcode) WHERE barcode IS NOT NULL;

-- Orders: when and how to deliver, and the customer's own PO number.
-- Payments (receipt vouchers): cheque number, date and bank, or the UPI/NEFT reference.
ALTER TABLE vouchers
    ADD COLUMN IF NOT EXISTS delivery_date DATE,
    ADD COLUMN IF NOT EXISTS delivery_note TEXT,
    ADD COLUMN IF NOT EXISTS customer_po TEXT,
    ADD COLUMN IF NOT EXISTS instrument_no TEXT,
    ADD COLUMN IF NOT EXISTS instrument_date DATE,
    ADD COLUMN IF NOT EXISTS bank_name TEXT,
    ADD COLUMN IF NOT EXISTS payment_ref TEXT;
