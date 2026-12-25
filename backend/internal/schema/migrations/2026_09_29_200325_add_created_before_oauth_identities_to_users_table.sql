alter table "users" add column "created_before_oauth_identities" boolean not null default '0';
update "users" set "created_before_oauth_identities" = true where "password" is null;
