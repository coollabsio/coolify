alter table "servers" add column if not exists "is_validating" boolean not null default '0';
