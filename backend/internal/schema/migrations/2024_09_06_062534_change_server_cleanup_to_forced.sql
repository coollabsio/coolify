alter table "server_settings"
    alter column "force_docker_cleanup" type boolean,
    alter column "force_docker_cleanup" set not null,
    alter column "force_docker_cleanup" set default '1',
    alter column "force_docker_cleanup" drop identity if exists;
comment on column "server_settings"."force_docker_cleanup" is NULL;
update "server_settings" set "force_docker_cleanup" = true, "docker_cleanup_frequency" = '*/10 * * * *', "updated_at" = date_trunc('second', now()) where "force_docker_cleanup" = false;
