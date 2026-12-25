create table "user_changelog_reads" (
    "id" bigserial not null primary key,
    "user_id" bigint not null,
    "release_tag" varchar(255) not null,
    "read_at" timestamp(0) without time zone not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "user_changelog_reads" add constraint "user_changelog_reads_user_id_foreign" foreign key ("user_id") references "users" ("id") on delete cascade;
alter table "user_changelog_reads" add constraint "user_changelog_reads_user_id_release_tag_unique" unique ("user_id", "release_tag");
create index "user_changelog_reads_user_id_index" on "user_changelog_reads" ("user_id");
create index "user_changelog_reads_release_tag_index" on "user_changelog_reads" ("release_tag");
