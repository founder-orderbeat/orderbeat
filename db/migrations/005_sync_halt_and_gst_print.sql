-- Migration 005: Strict Sync Halt Circuit Breaker & Full GST Print Metadata

BEGIN;

ALTER TABLE companies
    ADD COLUMN IF NOT EXISTS company_gstin TEXT,
    ADD COLUMN IF NOT EXISTS company_address TEXT,
    ADD COLUMN IF NOT EXISTS sync_halted BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS sync_halt_code TEXT,
    ADD COLUMN IF NOT EXISTS sync_halt_reason TEXT,
    ADD COLUMN IF NOT EXISTS sync_halt_source TEXT,
    ADD COLUMN IF NOT EXISTS sync_halted_at TIMESTAMPTZ;

UPDATE companies
SET company_gstin = COALESCE(company_gstin, '29AABCA1234F1Z5'),
    company_address = COALESCE(company_address, '100 Ft Road, Indiranagar, Bengaluru, Karnataka 560038')
WHERE id = '00000000-0000-0000-0000-000000000001';

UPDATE companies
SET company_gstin = COALESCE(company_gstin, '29AABCS5678G1Z9'),
    company_address = COALESCE(company_address, 'Kalidasa Road, Vijayanagar, Mysuru, Karnataka 570017')
WHERE id = '00000000-0000-0000-0000-000000000002';

COMMIT;
