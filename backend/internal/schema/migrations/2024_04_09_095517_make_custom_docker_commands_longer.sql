alter table "applications"
    alter column "custom_docker_run_options" type text,
    alter column "custom_docker_run_options" drop not null,
    alter column "custom_docker_run_options" drop default,
    alter column "custom_docker_run_options" drop identity if exists;
comment on column "applications"."custom_docker_run_options" is NULL;
