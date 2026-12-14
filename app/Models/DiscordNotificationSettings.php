<?php

namespace App\Models;

use App\Traits\TracksDeliveryFailures;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Notifications\Notifiable;

class DiscordNotificationSettings extends Model
{
    use Notifiable, TracksDeliveryFailures;

    public $timestamps = false;

    protected $fillable = [
        'team_id',

        'discord_enabled',
        'discord_webhook_url',

        'deployment_success_discord_notifications',
        'deployment_failure_discord_notifications',
        'status_change_discord_notifications',
        'restart_limit_reached_discord_notifications',
        'backup_success_discord_notifications',
        'backup_failure_discord_notifications',
        'scheduled_task_success_discord_notifications',
        'scheduled_task_failure_discord_notifications',
        'docker_cleanup_success_discord_notifications',
        'docker_cleanup_failure_discord_notifications',
        'server_disk_usage_discord_notifications',
        'server_reachable_discord_notifications',
        'server_unreachable_discord_notifications',
        'server_patch_discord_notifications',
        'server_auto_update_discord_notifications',
        'traefik_outdated_discord_notifications',
        'image_vulnerabilities_discord_notifications',
        'discord_ping_enabled',
        'discord_ping_text',
    ];

    protected $hidden = [
        'discord_webhook_url',
    ];

    protected $casts = [
        'docker_cleanup_failure_discord_notifications' => 'boolean',
        'docker_cleanup_success_discord_notifications' => 'boolean',
        'discord_enabled' => 'boolean',
        'discord_webhook_url' => 'encrypted',

        'deployment_success_discord_notifications' => 'boolean',
        'deployment_failure_discord_notifications' => 'boolean',
        'status_change_discord_notifications' => 'boolean',
        'restart_limit_reached_discord_notifications' => 'boolean',
        'backup_success_discord_notifications' => 'boolean',
        'backup_failure_discord_notifications' => 'boolean',
        'scheduled_task_success_discord_notifications' => 'boolean',
        'scheduled_task_failure_discord_notifications' => 'boolean',
        'docker_cleanup_discord_notifications' => 'boolean',
        'server_disk_usage_discord_notifications' => 'boolean',
        'server_reachable_discord_notifications' => 'boolean',
        'server_unreachable_discord_notifications' => 'boolean',
        'server_patch_discord_notifications' => 'boolean',
        'server_auto_update_discord_notifications' => 'boolean',
        'traefik_outdated_discord_notifications' => 'boolean',
        'image_vulnerabilities_discord_notifications' => 'boolean',
        'discord_ping_enabled' => 'boolean',
    ];

    public function team()
    {
        return $this->belongsTo(Team::class);
    }

    public function isEnabled()
    {
        return $this->discord_enabled;
    }

    public function isPingEnabled()
    {
        return $this->discord_ping_enabled;
    }

    /**
     * The mention text for critical events, for example "@here" or "<@&ROLE_ID>".
     */
    public function pingText(): string
    {
        return filled($this->discord_ping_text) ? trim($this->discord_ping_text) : '@here';
    }

    public function notificationChannelName(): string
    {
        return 'Discord';
    }

    protected function disableNotificationChannel(): void
    {
        $this->discord_enabled = false;
    }
}
