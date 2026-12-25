alter table "applications" add column "swarm_replicas" integer not null default '1';
alter table "applications" add column "swarm_placement_constraints" text null;
alter table "application_settings" add column "is_swarm_only_worker_nodes" boolean not null default '1';
