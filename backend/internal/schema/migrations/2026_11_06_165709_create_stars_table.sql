create table "stars" (
    "id" bigserial not null primary key,
    "user_id" bigint not null,
    "starrable_type" varchar(255) not null,
    "starrable_id" bigint not null,
    "position" integer not null default '0',
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "stars" add constraint "stars_user_id_foreign" foreign key ("user_id") references "users" ("id") on delete cascade;
create index "stars_starrable_type_starrable_id_index" on "stars" ("starrable_type", "starrable_id");
alter table "stars" add constraint "stars_user_id_starrable_type_starrable_id_unique" unique ("user_id", "starrable_type", "starrable_id");
