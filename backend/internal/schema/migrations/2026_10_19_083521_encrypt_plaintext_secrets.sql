alter table "gitlab_apps"
    alter column "app_secret" type text,
    alter column "app_secret" drop not null,
    alter column "app_secret" drop default,
    alter column "app_secret" drop identity if exists;
comment on column "gitlab_apps"."app_secret" is NULL;
-- go
