create table "activity_log" (
    "id" bigserial not null primary key,
    "log_name" varchar(255) null,
    "description" text not null,
    "subject_type" varchar(255) null,
    "subject_id" bigint null,
    "causer_type" varchar(255) null,
    "causer_id" bigint null,
    "properties" json null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
create index "subject" on "activity_log" ("subject_type", "subject_id");
create index "causer" on "activity_log" ("causer_type", "causer_id");
create index "activity_log_log_name_index" on "activity_log" ("log_name");
