alter table "applications" add column "post_deployment_command" varchar(255) null;
alter table "applications" add column "post_deployment_command_container" varchar(255) null;
alter table "applications" add column "pre_deployment_command" varchar(255) null;
alter table "applications" add column "pre_deployment_command_container" varchar(255) null;
