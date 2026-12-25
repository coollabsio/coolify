create table "tags" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "name" varchar(255) not null,
    "team_id" bigint null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "tags" add constraint "tags_team_id_foreign" foreign key ("team_id") references "teams" ("id") on delete cascade;
alter table "tags" add constraint "tags_uuid_unique" unique ("uuid");
alter table "tags" add constraint "tags_name_unique" unique ("name");
create table "taggables" (
    "tag_id" bigint not null,
    "taggable_id" bigint not null,
    "taggable_type" varchar(255) not null
);
alter table "taggables" add constraint "taggables_tag_id_foreign" foreign key ("tag_id") references "tags" ("id") on delete cascade;
alter table "taggables" add constraint "taggable_unique" unique ("tag_id", "taggable_id", "taggable_type");
