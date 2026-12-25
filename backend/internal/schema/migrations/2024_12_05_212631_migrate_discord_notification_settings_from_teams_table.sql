insert into "discord_notification_settings" (
    "team_id",
    "discord_enabled",
    "discord_webhook_url",
    "deployment_success_discord_notifications",
    "deployment_failure_discord_notifications",
    "backup_success_discord_notifications",
    "backup_failure_discord_notifications",
    "scheduled_task_success_discord_notifications",
    "scheduled_task_failure_discord_notifications",
    "status_change_discord_notifications",
    "server_disk_usage_discord_notifications"
)
select
    "id",
    coalesce("discord_enabled", false),
    "discord_webhook_url",
    coalesce("discord_notifications_deployments", false),
    coalesce("discord_notifications_deployments", true),
    coalesce("discord_notifications_database_backups", false),
    coalesce("discord_notifications_database_backups", true),
    coalesce("discord_notifications_scheduled_tasks", false),
    coalesce("discord_notifications_scheduled_tasks", true),
    coalesce("discord_notifications_status_changes", false),
    coalesce("discord_notifications_server_disk_usage", true)
from "teams" order by "id";
-- go
alter table "teams"
    drop column "discord_enabled",
    drop column "discord_webhook_url",
    drop column "discord_notifications_test",
    drop column "discord_notifications_deployments",
    drop column "discord_notifications_status_changes",
    drop column "discord_notifications_database_backups",
    drop column "discord_notifications_scheduled_tasks",
    drop column "discord_notifications_server_disk_usage";
