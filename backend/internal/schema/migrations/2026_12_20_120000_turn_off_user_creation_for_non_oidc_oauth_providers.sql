alter table "oauth_settings"
    alter column "allow_registration" type boolean,
    alter column "allow_registration" set not null,
    alter column "allow_registration" set default '0',
    alter column "allow_registration" drop identity if exists;
comment on column "oauth_settings"."allow_registration" is NULL;
update "oauth_settings" set "allow_registration" = false, "updated_at" = date_trunc('second', now()) where "provider" != 'oidc';
