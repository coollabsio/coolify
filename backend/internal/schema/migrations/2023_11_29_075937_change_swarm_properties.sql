alter table "server_settings" rename column "is_part_of_swarm" to "is_swarm_manager";
alter table "server_settings" add column "is_swarm_worker" boolean not null default '0';
