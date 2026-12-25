alter table "server_settings" add column "force_docker_cleanup" boolean not null default '0';
alter table "server_settings" add column "docker_cleanup_frequency" varchar(255) not null default '*/10 * * * *';
alter table "server_settings" add column "docker_cleanup_threshold" integer not null default '80';
update "server_settings" set "force_docker_cleanup" = "is_force_cleanup_enabled", "docker_cleanup_threshold" = "cleanup_after_percentage", "updated_at" = date_trunc('second', now());
alter table "server_settings" drop column "cleanup_after_percentage";
alter table "server_settings" drop column "is_force_cleanup_enabled";
