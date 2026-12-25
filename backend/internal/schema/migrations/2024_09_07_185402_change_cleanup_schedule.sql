alter table "server_settings"
    alter column "docker_cleanup_frequency" type varchar(255),
    alter column "docker_cleanup_frequency" set not null,
    alter column "docker_cleanup_frequency" set default '0 0 * * *',
    alter column "docker_cleanup_frequency" drop identity if exists;
comment on column "server_settings"."docker_cleanup_frequency" is NULL;
update "server_settings" set "docker_cleanup_frequency" = '0 0 * * *', "updated_at" = date_trunc('second', now()) where "force_docker_cleanup" = true and "docker_cleanup_frequency" = '*/10 * * * *';
