create table "scheduled_job_states" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "schedule_key" varchar(255) not null,
    "last_scheduled_for" timestamp(0) with time zone null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "scheduled_job_states" add constraint "scheduled_job_states_uuid_unique" unique ("uuid");
alter table "scheduled_job_states" add constraint "scheduled_job_states_schedule_key_unique" unique ("schedule_key");
create table "scheduled_job_deliveries" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "schedule_key" varchar(255) not null,
    "scheduled_for" timestamp(0) with time zone not null,
    "job_type" varchar(255) not null,
    "resource_id" bigint not null,
    "payload" json null,
    "status" varchar(255) not null default 'pending',
    "claim_token" varchar(255) null,
    "enqueued_at" timestamp(0) with time zone null,
    "started_at" timestamp(0) with time zone null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "scheduled_job_deliveries" add constraint "scheduled_job_deliveries_schedule_key_scheduled_for_unique" unique ("schedule_key", "scheduled_for");
create index "scheduled_job_deliveries_status_created_at_index" on "scheduled_job_deliveries" ("status", "created_at");
alter table "scheduled_job_deliveries" add constraint "scheduled_job_deliveries_uuid_unique" unique ("uuid");
