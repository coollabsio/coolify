create table "application_deployment_queues" (
    "id" bigserial not null primary key,
    "application_id" varchar(255) not null,
    "deployment_uuid" varchar(255) not null,
    "pull_request_id" integer not null default '0',
    "force_rebuild" boolean not null default '0',
    "commit" varchar(255) not null default 'HEAD',
    "status" varchar(255) not null default 'queued',
    "is_webhook" boolean not null default '0',
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "application_deployment_queues" add constraint "application_deployment_queues_deployment_uuid_unique" unique ("deployment_uuid");
