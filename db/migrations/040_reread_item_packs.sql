-- Pack sizes were read from Tally the wrong way round: Tally keeps
-- "Where DENOMINATOR <base> = CONVERSION <alternate>" (12 Pcs = 1 Box), and
-- items came in as 1 Box = 1/12 Pcs. Ask the connector of every company with
-- items from Tally to read all its items again, which rewrites their packs.
INSERT INTO tally_field_state (company_id, resync_item)
SELECT company_id, gen_random_uuid()::text
FROM (SELECT DISTINCT company_id FROM stock_items WHERE tally_guid IS NOT NULL) c
ON CONFLICT (company_id) DO UPDATE SET resync_item = EXCLUDED.resync_item;

-- The add-on reads from its saved position, so it goes back to the start.
UPDATE sync_stream_watermarks w SET last_alter_id = 0
WHERE w.stream_name = 'STOCK_ITEM'
  AND EXISTS (SELECT 1 FROM stock_items s WHERE s.company_id = w.company_id AND s.tally_guid IS NOT NULL);
