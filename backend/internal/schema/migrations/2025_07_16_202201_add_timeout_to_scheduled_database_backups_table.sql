alter table "scheduled_database_backups" add column "timeout" integer not null default '3600';
