create table "shared_environment_variables" (
    "id" bigserial not null primary key,
    "key" varchar(255) not null,
    "value" varchar(255) null,
    "is_shown_once" boolean not null default '0',
    "type" varchar(255) check ("type" in ('team', 'project', 'environment')) not null default 'team',
    "team_id" bigint not null,
    "project_id" bigint null,
    "environment_id" bigint null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "shared_environment_variables" add constraint "shared_environment_variables_team_id_foreign" foreign key ("team_id") references "teams" ("id") on delete cascade;
alter table "shared_environment_variables" add constraint "shared_environment_variables_project_id_foreign" foreign key ("project_id") references "projects" ("id") on delete cascade;
alter table "shared_environment_variables" add constraint "shared_environment_variables_environment_id_foreign" foreign key ("environment_id") references "environments" ("id") on delete cascade;
alter table "shared_environment_variables" add constraint "shared_environment_variables_key_project_id_team_id_unique" unique ("key", "project_id", "team_id");
alter table "shared_environment_variables" add constraint "shared_environment_variables_key_environment_id_team_id_unique" unique ("key", "environment_id", "team_id");
