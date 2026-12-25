alter table "swarm_dockers" add column "network" varchar(255) not null;
alter table "swarm_dockers" add constraint "swarm_dockers_server_id_network_unique" unique ("server_id", "network");
