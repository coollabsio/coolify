alter table "users" add column "created_by_invitation" boolean not null default '0';
update "users" set "created_by_invitation" = true where "password" is not null and "force_password_reset" = true and not exists (select 1 from "oauth_identities" where "oauth_identities"."user_id" = "users"."id");
