alter table "application_settings" add column if not exists "inject_build_args_to_dockerfile" boolean not null default '1';
alter table "application_settings" add column if not exists "include_source_commit_in_build" boolean not null default '0';
