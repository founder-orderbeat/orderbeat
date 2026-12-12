-- Fields filled in on an invoice itself, such as the transporter or LR number.
ALTER TABLE order_fields DROP CONSTRAINT IF EXISTS order_fields_applies_to_check;
ALTER TABLE order_fields ADD CONSTRAINT order_fields_applies_to_check CHECK (applies_to IN ('ORDER', 'LINE', 'PAYMENT', 'INVOICE'));
