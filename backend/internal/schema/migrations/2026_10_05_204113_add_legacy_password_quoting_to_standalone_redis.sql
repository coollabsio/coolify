alter table "standalone_redis" add column "legacy_password_quoting" boolean not null default '0';
update "standalone_redis" set "legacy_password_quoting" = true;
