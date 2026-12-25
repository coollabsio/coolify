alter table "standalone_postgresqls" add column "custom_docker_run_options" text null;
alter table "standalone_mysqls" add column "custom_docker_run_options" text null;
alter table "standalone_mariadbs" add column "custom_docker_run_options" text null;
alter table "standalone_redis" add column "custom_docker_run_options" text null;
alter table "standalone_clickhouses" add column "custom_docker_run_options" text null;
alter table "standalone_dragonflies" add column "custom_docker_run_options" text null;
alter table "standalone_keydbs" add column "custom_docker_run_options" text null;
alter table "standalone_mongodbs" add column "custom_docker_run_options" text null;
