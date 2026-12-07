-- Sales manager teams: each user may report to one manager in the same company.
-- A SALES_MGR sees their own data plus the data of users whose manager_user_id is them.
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS manager_user_id UUID REFERENCES users(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_users_manager ON users (company_id, manager_user_id);

-- A user cannot be their own manager.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'users_manager_not_self') THEN
        ALTER TABLE users ADD CONSTRAINT users_manager_not_self CHECK (manager_user_id IS NULL OR manager_user_id <> id);
    END IF;
END
$$;
