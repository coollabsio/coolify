-- no transaction
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_server_settings_server_id ON server_settings (server_id);
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_team_user_user_id ON team_user (user_id);
