alter table "team_user" add column if not exists "access" json null;
alter table "personal_access_tokens" add column if not exists "scopes" json null;
-- go
