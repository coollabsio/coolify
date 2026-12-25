alter table "applications"
    alter column "post_deployment_command" type text,
    alter column "post_deployment_command" drop not null,
    alter column "post_deployment_command" drop default,
    alter column "post_deployment_command" drop identity if exists;
alter table "applications"
    alter column "pre_deployment_command" type text,
    alter column "pre_deployment_command" drop not null,
    alter column "pre_deployment_command" drop default,
    alter column "pre_deployment_command" drop identity if exists;
comment on column "applications"."post_deployment_command" is NULL;
comment on column "applications"."pre_deployment_command" is NULL;
