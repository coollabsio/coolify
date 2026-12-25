create table "team_user" (
    "id" bigserial not null primary key,
    "team_id" bigint not null,
    "user_id" bigint not null,
    "role" varchar(255) not null default 'member',
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "team_user" add constraint "team_user_team_id_user_id_unique" unique ("team_id", "user_id");
