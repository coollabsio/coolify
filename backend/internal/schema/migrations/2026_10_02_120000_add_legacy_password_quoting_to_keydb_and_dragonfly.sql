alter table "standalone_keydbs" add column "legacy_password_quoting" boolean not null default '0';
update "standalone_keydbs" set "legacy_password_quoting" = true;
alter table "standalone_dragonflies" add column "legacy_password_quoting" boolean not null default '0';
update "standalone_dragonflies" set "legacy_password_quoting" = true;
