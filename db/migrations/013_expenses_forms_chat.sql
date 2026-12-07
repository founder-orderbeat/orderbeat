ALTER TABLE field_expenses ADD COLUMN IF NOT EXISTS travel_mode TEXT NOT NULL DEFAULT 'BIKE';
ALTER TABLE field_expenses ADD COLUMN IF NOT EXISTS odometer_start_km NUMERIC(10,2);
ALTER TABLE field_expenses ADD COLUMN IF NOT EXISTS odometer_end_km NUMERIC(10,2);
ALTER TABLE field_expenses ADD COLUMN IF NOT EXISTS calculated_km NUMERIC(8,2);

CREATE TABLE IF NOT EXISTS custom_forms (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    fields_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_custom_forms_company ON custom_forms(company_id, created_at DESC);

CREATE TABLE IF NOT EXISTS custom_form_responses (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    form_id UUID NOT NULL REFERENCES custom_forms(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    party_id UUID REFERENCES parties(id) ON DELETE SET NULL,
    answers_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    submitted_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_custom_form_responses_form ON custom_form_responses(company_id, form_id, submitted_at DESC);

CREATE TABLE IF NOT EXISTS team_chat_messages (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    channel TEXT NOT NULL DEFAULT 'GENERAL',
    sender_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    sender_name TEXT NOT NULL DEFAULT '',
    sender_role TEXT NOT NULL DEFAULT '',
    recipient_id UUID REFERENCES users(id) ON DELETE SET NULL,
    body TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_team_chat_company_channel ON team_chat_messages(company_id, channel, created_at DESC);

ALTER TABLE custom_forms ENABLE ROW LEVEL SECURITY;
ALTER TABLE custom_form_responses ENABLE ROW LEVEL SECURITY;
ALTER TABLE team_chat_messages ENABLE ROW LEVEL SECURITY;

DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE tablename = 'custom_forms' AND policyname = 'tenant_isolation_custom_forms') THEN
    CREATE POLICY tenant_isolation_custom_forms ON custom_forms
      USING (company_id = current_setting('app.current_company_id', true)::uuid)
      WITH CHECK (company_id = current_setting('app.current_company_id', true)::uuid);
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE tablename = 'custom_form_responses' AND policyname = 'tenant_isolation_custom_form_responses') THEN
    CREATE POLICY tenant_isolation_custom_form_responses ON custom_form_responses
      USING (company_id = current_setting('app.current_company_id', true)::uuid)
      WITH CHECK (company_id = current_setting('app.current_company_id', true)::uuid);
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE tablename = 'team_chat_messages' AND policyname = 'tenant_isolation_team_chat_messages') THEN
    CREATE POLICY tenant_isolation_team_chat_messages ON team_chat_messages
      USING (company_id = current_setting('app.current_company_id', true)::uuid)
      WITH CHECK (company_id = current_setting('app.current_company_id', true)::uuid);
  END IF;
END $$;
