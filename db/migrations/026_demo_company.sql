-- 026: demo workspace for prospects.
-- A company marked is_demo holds sample data that is wiped and re-created
-- every night (and on demand by a super-admin). Its users sign in from the
-- public sandbox page without an SMS code; nothing in it reaches Tally,
-- SMS or other outside services.
ALTER TABLE companies ADD COLUMN IF NOT EXISTS is_demo BOOLEAN NOT NULL DEFAULT FALSE;
