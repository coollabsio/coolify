alter table "applications" add column "docker_compose_location" varchar(255) null default '/docker-compose.yaml';
alter table "applications" add column "docker_compose_pr_location" varchar(255) null default '/docker-compose.yaml';
alter table "applications" add column "docker_compose" text null;
alter table "applications" add column "docker_compose_pr" text null;
alter table "applications" add column "docker_compose_raw" text null;
alter table "applications" add column "docker_compose_pr_raw" text null;
alter table "applications" add column "docker_compose_domains" text null;
