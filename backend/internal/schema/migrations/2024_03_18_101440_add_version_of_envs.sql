alter table "environment_variables" add column "version" varchar(255) not null default '4.0.0-beta.239';
alter table "shared_environment_variables" add column "version" varchar(255) not null default '4.0.0-beta.239';
