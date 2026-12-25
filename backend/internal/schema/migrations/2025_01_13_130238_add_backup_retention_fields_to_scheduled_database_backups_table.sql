alter table "scheduled_database_backups" rename column "number_of_backups_locally" to "database_backup_retention_amount_locally";
alter table "scheduled_database_backups"
    alter column "database_backup_retention_amount_locally" type integer,
    alter column "database_backup_retention_amount_locally" set not null,
    alter column "database_backup_retention_amount_locally" set default '0',
    alter column "database_backup_retention_amount_locally" drop identity if exists;
alter table "scheduled_database_backups" add column "database_backup_retention_days_locally" integer not null default '0';
alter table "scheduled_database_backups" add column "database_backup_retention_max_storage_locally" decimal(17, 7) not null default '0';
alter table "scheduled_database_backups" add column "database_backup_retention_amount_s3" integer not null default '0';
alter table "scheduled_database_backups" add column "database_backup_retention_days_s3" integer not null default '0';
alter table "scheduled_database_backups" add column "database_backup_retention_max_storage_s3" decimal(17, 7) not null default '0';
comment on column "scheduled_database_backups"."database_backup_retention_amount_locally" is NULL;
