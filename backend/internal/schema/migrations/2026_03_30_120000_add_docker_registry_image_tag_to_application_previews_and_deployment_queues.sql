alter table "application_previews" add column "docker_registry_image_tag" varchar(255) null;
alter table "application_deployment_queues" add column "docker_registry_image_tag" varchar(255) null;
