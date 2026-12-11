<?php

namespace App\Models;

use App\Traits\TracksDeliveryFailures;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Notifications\Notifiable;

class PushoverNotificationSettings extends Model
{
    use Notifiable, TracksDeliveryFailures;

    public $timestamps = false;

    protected $fillable = [
        'team_id',

        'pushover_enabled',
        'pushover_user_key',
        'pushover_api_token',

        'deployment_success_pushover_notifications',
        'deployment_failure_pushover_notifications',
        'status_change_pushover_notifications',
        'restart_limit_reached_pushover_notifications',
        'backup_success_pushover_notifications',
        'backup_failure_pushover_notifications',
        'scheduled_task_success_pushover_notifications',
        'scheduled_task_failure_pushover_notifications',
        'docker_cleanup_success_pushover_notifications',
        'docker_cleanup_failure_pushover_notifications',
        'server_disk_usage_pushover_notifications',
        'server_reachable_pushover_notifications',
        'server_unreachable_pushover_notifications',
        'server_patch_pushover_notifications',
        'server_auto_update_pushover_notifications',
        'traefik_outdated_pushover_notifications',
        'image_vulnerabilities_pushover_notifications',
    ];

    protected $hidden = [
        'pushover_user_key',
        'pushover_api_token',
    ];

    protected $casts = [
        'docker_cleanup_failure_pushover_notifications' => 'boolean',
        'docker_cleanup_success_pushover_notifications' => 'boolean',
        'pushover_enabled' => 'boolean',
        'pushover_user_key' => 'encrypted',
        'pushover_api_token' => 'encrypted',

        'deployment_success_pushover_notifications' => 'boolean',
        'deployment_failure_pushover_notifications' => 'boolean',
        'status_change_pushover_notifications' => 'boolean',
        'restart_limit_reached_pushover_notifications' => 'boolean',
        'backup_success_pushover_notifications' => 'boolean',
        'backup_failure_pushover_notifications' => 'boolean',
        'scheduled_task_success_pushover_notifications' => 'boolean',
        'scheduled_task_failure_pushover_notifications' => 'boolean',
        'docker_cleanup_pushover_notifications' => 'boolean',
        'server_disk_usage_pushover_notifications' => 'boolean',
        'server_reachable_pushover_notifications' => 'boolean',
        'server_unreachable_pushover_notifications' => 'boolean',
        'server_patch_pushover_notifications' => 'boolean',
        'server_auto_update_pushover_notifications' => 'boolean',
        'traefik_outdated_pushover_notifications' => 'boolean',
        'image_vulnerabilities_pushover_notifications' => 'boolean',
    ];

    public function team()
    {
        return $this->belongsTo(Team::class);
    }

    public function isEnabled()
    {
        return $this->pushover_enabled;
    }

    public function notificationChannelName(): string
    {
        return 'Pushover';
    }

    protected function disableNotificationChannel(): void
    {
        $this->pushover_enabled = false;
    }
}
