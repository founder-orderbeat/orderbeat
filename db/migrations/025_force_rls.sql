-- Row-level security does not apply to a table's owner unless forced. If the
-- app's own login (orderbeat_app) owns a table - as happened when production
-- migrations were run with that login - force RLS on it so the app is still
-- held to the company rules.
--
-- Tables owned by another role (orderbeat_owner, postgres) are left alone:
-- the app is not their owner so RLS already applies to it, and forcing would
-- make data fixes in later migrations, run as the owner, silently change no rows.
DO $$
DECLARE r RECORD;
BEGIN
    FOR r IN
        SELECT c.relname FROM pg_class c
        JOIN pg_roles o ON o.oid = c.relowner
        WHERE c.relkind = 'r' AND c.relnamespace = 'public'::regnamespace
          AND c.relrowsecurity AND o.rolname = 'orderbeat_app'
    LOOP
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', r.relname);
    END LOOP;
END
$$;
