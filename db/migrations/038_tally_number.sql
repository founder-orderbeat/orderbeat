-- The number Tally saved a voucher under, when it gave its own.
ALTER TABLE vouchers ADD COLUMN IF NOT EXISTS tally_number TEXT;
