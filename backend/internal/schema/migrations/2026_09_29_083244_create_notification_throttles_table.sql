create table "notification_throttles" (
    "id" bigserial not null primary key,
    "notifiable_type" varchar(255) not null,
    "notifiable_id" bigint not null,
    "notification" varchar(255) not null,
    "sent_at" timestamp(0) with time zone not null
);
create index "notification_throttles_notifiable_type_notifiable_id_index" on "notification_throttles" ("notifiable_type", "notifiable_id");
alter table "notification_throttles" add constraint "notification_throttles_notifiable_type_notifiable_id_notification_unique" unique ("notifiable_type", "notifiable_id", "notification");
insert into "notification_throttles" ("notifiable_type", "notifiable_id", "notification", "sent_at")
    select 'App\Models\Server', "id", 'App\Notifications\Server\Unreachable', coalesce("updated_at", date_trunc('second', now())) from "servers"
    where "unreachable_notification_sent" = true order by "id";
insert into "notification_throttles" ("notifiable_type", "notifiable_id", "notification", "sent_at")
    select 'App\Models\ScheduledDatabaseBackup', "id", 'App\Notifications\Database\BackupMissing', "missing_backup_notification_sent_at"
    from "scheduled_database_backups" where "missing_backup_notification_sent_at" is not null order by "id";
alter table "servers" drop column "unreachable_notification_sent";
alter table "scheduled_database_backups" drop column "missing_backup_notification_sent_at";
