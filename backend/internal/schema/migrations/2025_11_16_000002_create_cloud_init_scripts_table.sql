-- unless table cloud_init_scripts
create table if not exists "cloud_init_scripts" (
    "id" bigserial not null primary key,
    "team_id" bigint not null,
    "name" varchar(255) not null,
    "script" text not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "cloud_init_scripts" add constraint "cloud_init_scripts_team_id_foreign" foreign key ("team_id") references "teams" ("id") on delete cascade;
-- end
