create table "audit_events" (
    "id" bigserial not null primary key,
    "team_id" bigint null,
    "event" varchar(255) not null,
    "source" varchar(32) not null,
    "action" varchar(64) not null,
    "actor_type" varchar(32) not null,
    "actor_id" bigint null,
    "actor_name" varchar(255) null,
    "actor_email" varchar(255) null,
    "actor_token_id" bigint null,
    "actor_token_name" varchar(255) null,
    "resource_type" varchar(255) null,
    "resource_uuid" varchar(255) null,
    "resource_name" varchar(255) null,
    "description" text not null,
    "metadata" json null,
    "ip_address" varchar(45) null,
    "user_agent" varchar(200) null,
    "created_at" timestamp(0) without time zone not null default CURRENT_TIMESTAMP
);
create index "audit_events_created_at_index" on "audit_events" ("created_at");
create index "audit_events_team_id_created_at_id_index" on "audit_events" ("team_id", "created_at", "id");
create index "audit_events_team_id_action_created_at_id_index" on "audit_events" ("team_id", "action", "created_at", "id");
create index "audit_events_team_id_source_created_at_id_index" on "audit_events" ("team_id", "source", "created_at", "id");
create index "audit_events_team_id_resource_type_resource_uuid_created_at_index" on "audit_events" ("team_id", "resource_type", "resource_uuid", "created_at");
create index "audit_events_team_id_actor_id_created_at_index" on "audit_events" ("team_id", "actor_id", "created_at");
