alter table "environment_variables" add column "is_multiline" boolean not null default '0';
alter table "shared_environment_variables" add column "is_multiline" boolean not null default '0';
