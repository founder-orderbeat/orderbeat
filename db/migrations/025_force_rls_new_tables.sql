-- Row-level security does not apply to a table's owner unless forced. Where
-- migrations 019-024 were run as the app's own login (orderbeat_app), that
-- login owns these tables and would otherwise see every company's rows.
-- Forcing it is harmless where another role owns them.
DO $$
DECLARE tbl TEXT;
BEGIN
    FOREACH tbl IN ARRAY ARRAY[
        'item_units', 'tally_units', 'unit_aliases',
        'price_lists', 'price_list_rates', 'stock_returns', 'rep_substitutions', 'sales_history', 'rep_plans', 'suggestion_events',
        'reorder_links', 'launch_campaigns', 'festival_calendar',
        'tdl_clients', 'tdl_settings', 'tdl_sync_runs', 'tdl_sync_events'
    ] LOOP
        IF to_regclass(tbl) IS NOT NULL THEN
            EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', tbl);
        END IF;
    END LOOP;
END
$$;
