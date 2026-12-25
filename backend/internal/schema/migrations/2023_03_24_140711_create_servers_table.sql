create table "servers" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "name" varchar(255) not null,
    "description" varchar(255) null,
    "ip" varchar(255) not null,
    "port" integer not null default '22',
    "user" varchar(255) not null default 'root',
    "team_id" bigint not null,
    "private_key_id" bigint not null,
    "proxy" json null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "servers" add constraint "servers_uuid_unique" unique ("uuid");
