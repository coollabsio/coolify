alter table "applications"
    alter column "manual_webhook_secret_github" type text,
    alter column "manual_webhook_secret_github" drop not null,
    alter column "manual_webhook_secret_github" drop default,
    alter column "manual_webhook_secret_github" drop identity if exists;
alter table "applications"
    alter column "manual_webhook_secret_gitlab" type text,
    alter column "manual_webhook_secret_gitlab" drop not null,
    alter column "manual_webhook_secret_gitlab" drop default,
    alter column "manual_webhook_secret_gitlab" drop identity if exists;
alter table "applications"
    alter column "manual_webhook_secret_bitbucket" type text,
    alter column "manual_webhook_secret_bitbucket" drop not null,
    alter column "manual_webhook_secret_bitbucket" drop default,
    alter column "manual_webhook_secret_bitbucket" drop identity if exists;
alter table "applications"
    alter column "manual_webhook_secret_gitea" type text,
    alter column "manual_webhook_secret_gitea" drop not null,
    alter column "manual_webhook_secret_gitea" drop default,
    alter column "manual_webhook_secret_gitea" drop identity if exists;
comment on column "applications"."manual_webhook_secret_github" is NULL;
comment on column "applications"."manual_webhook_secret_gitlab" is NULL;
comment on column "applications"."manual_webhook_secret_bitbucket" is NULL;
comment on column "applications"."manual_webhook_secret_gitea" is NULL;
-- go
