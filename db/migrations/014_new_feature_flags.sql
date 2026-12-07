INSERT INTO platform_feature_flags (flag_key, description, default_enabled) VALUES
    ('live_map_compliance', 'Live Field Map (OpenStreetMap) & GPS/App Compliance Alerts', TRUE),
    ('sales_targets', 'Sales Targets & Rep Leaderboard', TRUE),
    ('pjp_adherence', 'PJP Approval Queue & Beat Adherence', TRUE),
    ('csv_reports', '1-Click CSV Report Exports', TRUE),
    ('expenses_conveyance', 'Field Expense & Odometer Conveyance Claims', TRUE),
    ('custom_forms', 'Custom Forms & Merchandising Surveys', TRUE),
    ('team_chat', 'Internal Team Chat Channels', TRUE)
ON CONFLICT (flag_key) DO NOTHING;
