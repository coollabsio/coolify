create table "standalone_redis" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "name" varchar(255) not null,
    "description" varchar(255) null,
    "redis_password" text not null,
    "redis_conf" text null,
    "status" varchar(255) not null default 'exited',
    "image" varchar(255) not null default 'redis:7.2',
    "is_public" boolean not null default '0',
    "public_port" integer null,
    "ports_mappings" text null,
    "limits_memory" varchar(255) not null default '0',
    "limits_memory_swap" varchar(255) not null default '0',
    "limits_memory_swappiness" integer not null default '60',
    "limits_memory_reservation" varchar(255) not null default '0',
    "limits_cpus" varchar(255) not null default '0',
    "limits_cpuset" varchar(255) null default '0',
    "limits_cpu_shares" integer not null default '1024',
    "started_at" timestamp(0) without time zone null,
    "destination_type" varchar(255) not null,
    "destination_id" bigint not null,
    "environment_id" bigint null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
create index "standalone_redis_destination_type_destination_id_index" on "standalone_redis" ("destination_type", "destination_id");
alter table "standalone_redis" add constraint "standalone_redis_uuid_unique" unique ("uuid");
