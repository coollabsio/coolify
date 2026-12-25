create table "server_settings" (
    "id" bigserial not null primary key,
    "is_part_of_swarm" boolean not null default '0',
    "is_jump_server" boolean not null default '0',
    "is_build_server" boolean not null default '0',
    "is_reachable" boolean not null default '0',
    "is_usable" boolean not null default '0',
    "server_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
