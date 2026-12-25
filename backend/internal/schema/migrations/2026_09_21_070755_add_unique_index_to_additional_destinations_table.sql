alter table "additional_destinations" add constraint "additional_destinations_application_server_docker_unique" unique ("application_id", "server_id", "standalone_docker_id");
