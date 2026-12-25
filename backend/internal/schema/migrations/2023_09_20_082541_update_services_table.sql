alter table "services" add column "server_id" bigint null;
alter table "services" add column "description" text null;
alter table "services" add column "docker_compose_raw" text not null;
alter table "services" add column "docker_compose" text null;
