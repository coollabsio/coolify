<?php

namespace App\Models;

use App\Traits\TracksDeliveryFailures;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Notifications\Notifiable;

class TelegramNotificationSettings extends Model
{
    use Notifiable, TracksDeliveryFailures;

    public $timestamps = false;

    protected $fillable = [
        'team_id',

        'telegram_enabled',
        'telegram_token',
        'telegram_chat_id',

        'deployment_success_telegram_notifications',
        'deployment_failure_telegram_notifications',
        'status_change_telegram_notifications',
        'restart_limit_reached_telegram_notifications',
        'backup_success_telegram_notifications',
        'backup_failure_telegram_notifications',
        'scheduled_task_success_telegram_notifications',
        'scheduled_task_failure_telegram_notifications',
        'docker_cleanup_success_telegram_notifications',
        'docker_cleanup_failure_telegram_notifications',
        'server_disk_usage_telegram_notifications',
        'server_reachable_telegram_notifications',
        'server_unreachable_telegram_notifications',
        'server_patch_telegram_notifications',
        'server_auto_update_telegram_notifications',
        'traefik_outdated_telegram_notifications',
        'image_vulnerabilities_telegram_notifications',

        'telegram_notifications_deployment_success_thread_id',
        'telegram_notifications_deployment_failure_thread_id',
        'telegram_notifications_status_change_thread_id',
        'telegram_notifications_restart_limit_reached_thread_id',
        'telegram_notifications_backup_success_thread_id',
        'telegram_notifications_backup_failure_thread_id',
        'telegram_notifications_scheduled_task_success_thread_id',
        'telegram_notifications_scheduled_task_failure_thread_id',
        'telegram_notifications_docker_cleanup_success_thread_id',
        'telegram_notifications_docker_cleanup_failure_thread_id',
        'telegram_notifications_server_disk_usage_thread_id',
        'telegram_notifications_server_reachable_thread_id',
        'telegram_notifications_server_unreachable_thread_id',
        'telegram_notifications_server_patch_thread_id',
        'telegram_notifications_server_auto_update_thread_id',
        'telegram_notifications_traefik_outdated_thread_id',
        'telegram_notifications_image_vulnerabilities_thread_id',
    ];

    protected $hidden = [
        'telegram_token',
        'telegram_chat_id',
        'telegram_notifications_deployment_success_thread_id',
        'telegram_notifications_deployment_failure_thread_id',
        'telegram_notifications_status_change_thread_id',
        'telegram_notifications_restart_limit_reached_thread_id',
        'telegram_notifications_backup_success_thread_id',
        'telegram_notifications_backup_failure_thread_id',
        'telegram_notifications_scheduled_task_success_thread_id',
        'telegram_notifications_scheduled_task_failure_thread_id',
        'telegram_notifications_docker_cleanup_success_thread_id',
        'telegram_notifications_docker_cleanup_failure_thread_id',
        'telegram_notifications_server_disk_usage_thread_id',
        'telegram_notifications_server_reachable_thread_id',
        'telegram_notifications_server_unreachable_thread_id',
        'telegram_notifications_server_patch_thread_id',
        'telegram_notifications_server_auto_update_thread_id',
        'telegram_notifications_traefik_outdated_thread_id',
        'telegram_notifications_image_vulnerabilities_thread_id',
    ];

    protected $casts = [
        'docker_cleanup_failure_telegram_notifications' => 'boolean',
        'docker_cleanup_success_telegram_notifications' => 'boolean',
        'telegram_enabled' => 'boolean',
        'telegram_token' => 'encrypted',
        'telegram_chat_id' => 'encrypted',

        'deployment_success_telegram_notifications' => 'boolean',
        'deployment_failure_telegram_notifications' => 'boolean',
        'status_change_telegram_notifications' => 'boolean',
        'restart_limit_reached_telegram_notifications' => 'boolean',
        'backup_success_telegram_notifications' => 'boolean',
        'backup_failure_telegram_notifications' => 'boolean',
        'scheduled_task_success_telegram_notifications' => 'boolean',
        'scheduled_task_failure_telegram_notifications' => 'boolean',
        'docker_cleanup_telegram_notifications' => 'boolean',
        'server_disk_usage_telegram_notifications' => 'boolean',
        'server_reachable_telegram_notifications' => 'boolean',
        'server_unreachable_telegram_notifications' => 'boolean',
        'server_patch_telegram_notifications' => 'boolean',
        'server_auto_update_telegram_notifications' => 'boolean',
        'traefik_outdated_telegram_notifications' => 'boolean',
        'image_vulnerabilities_telegram_notifications' => 'boolean',

        'telegram_notifications_deployment_success_thread_id' => 'encrypted',
        'telegram_notifications_deployment_failure_thread_id' => 'encrypted',
        'telegram_notifications_status_change_thread_id' => 'encrypted',
        'telegram_notifications_restart_limit_reached_thread_id' => 'encrypted',
        'telegram_notifications_backup_success_thread_id' => 'encrypted',
        'telegram_notifications_backup_failure_thread_id' => 'encrypted',
        'telegram_notifications_scheduled_task_success_thread_id' => 'encrypted',
        'telegram_notifications_scheduled_task_failure_thread_id' => 'encrypted',
        'telegram_notifications_docker_cleanup_success_thread_id' => 'encrypted',
        'telegram_notifications_docker_cleanup_failure_thread_id' => 'encrypted',
        'telegram_notifications_server_disk_usage_thread_id' => 'encrypted',
        'telegram_notifications_server_reachable_thread_id' => 'encrypted',
        'telegram_notifications_server_unreachable_thread_id' => 'encrypted',
        'telegram_notifications_server_patch_thread_id' => 'encrypted',
        'telegram_notifications_server_auto_update_thread_id' => 'encrypted',
        'telegram_notifications_traefik_outdated_thread_id' => 'encrypted',
        'telegram_notifications_image_vulnerabilities_thread_id' => 'encrypted',
    ];

    public function team()
    {
        return $this->belongsTo(Team::class);
    }

    public function isEnabled()
    {
        return $this->telegram_enabled;
    }

    public function notificationChannelName(): string
    {
        return 'Telegram';
    }

    protected function disableNotificationChannel(): void
    {
        $this->telegram_enabled = false;
    }
}
