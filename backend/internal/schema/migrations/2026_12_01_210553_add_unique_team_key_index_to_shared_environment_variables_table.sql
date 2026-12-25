LOCK TABLE shared_environment_variables IN SHARE ROW EXCLUSIVE MODE;
-- go
CREATE UNIQUE INDEX IF NOT EXISTS shared_environment_variables_team_key_unique ON shared_environment_variables (team_id, key) WHERE type = 'team';
