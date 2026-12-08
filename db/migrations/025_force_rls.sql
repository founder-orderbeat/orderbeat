-- Row-level security does not apply to a table's owner unless forced. Where
-- migrations were run as the app's own login (orderbeat_app), that login owns
-- the tables and would see every company's rows. Force it on every table that
-- has RLS enabled, so the app is held to the same rules as in development
-- (where another role owns the tables). Harmless where another role owns them.
DO $$
DECLARE r RECORD;
BEGIN
    FOR r IN
        SELECT c.relname FROM pg_class c
        WHERE c.relkind = 'r' AND c.relnamespace = 'public'::regnamespace AND c.relrowsecurity
    LOOP
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', r.relname);
    END LOOP;
END
$$;
