ALTER TABLE shared_environment_variables DROP CONSTRAINT IF EXISTS shared_environment_variables_type_check;
ALTER TABLE shared_environment_variables ADD CONSTRAINT shared_environment_variables_type_check CHECK (type IN ('team', 'project', 'environment', 'server'));
alter table "shared_environment_variables" add column "server_id" bigint null;
alter table "shared_environment_variables" add constraint "shared_environment_variables_server_id_foreign" foreign key ("server_id") references "servers" ("id") on delete cascade;
alter table "shared_environment_variables" add constraint "shared_environment_variables_key_server_id_team_id_unique" unique ("key", "server_id", "team_id");
