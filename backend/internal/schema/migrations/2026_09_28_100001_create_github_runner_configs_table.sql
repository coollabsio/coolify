create table "github_runner_configs" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "server_id" bigint not null,
    "github_app_id" bigint not null,
    "labels" json not null,
    "is_enabled" boolean not null default '1',
    "is_dedicated" boolean not null default '0',
    "max_runners" smallint not null default '2',
    "docker_mode" varchar(255) not null default 'none',
    "runner_image" varchar(255) null,
    "cpu_limit" varchar(255) null,
    "memory_limit" varchar(255) null,
    "capacity_wait_timeout" integer not null default '60',
    "idle_timeout" integer not null default '10',
    "job_timeout" integer not null default '360',
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "github_runner_configs" add constraint "github_runner_configs_server_id_foreign" foreign key ("server_id") references "servers" ("id") on delete cascade;
alter table "github_runner_configs" add constraint "github_runner_configs_github_app_id_foreign" foreign key ("github_app_id") references "github_apps" ("id") on delete cascade;
alter table "github_runner_configs" add constraint "github_runner_configs_uuid_unique" unique ("uuid");
alter table "github_runner_configs" add constraint "github_runner_configs_server_id_unique" unique ("server_id");
