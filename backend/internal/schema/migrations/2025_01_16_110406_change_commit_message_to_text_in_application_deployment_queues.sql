alter table "application_deployment_queues"
    alter column "commit_message" type text,
    alter column "commit_message" drop not null,
    alter column "commit_message" drop default,
    alter column "commit_message" drop identity if exists;
comment on column "application_deployment_queues"."commit_message" is NULL;
