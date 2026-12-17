<?php

namespace App\Livewire\Notifications;

use App\Livewire\Notifications\Concerns\ThrottlesTestNotifications;
use App\Livewire\Notifications\Concerns\TogglesNotificationEvents;
use App\Models\DiscordNotificationSettings;
use App\Models\Team;
use App\Notifications\Test;
use App\Rules\SafeWebhookUrl;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Discord extends Component
{
    use AuthorizesRequests, ThrottlesTestNotifications, TogglesNotificationEvents;

    public Team $team;

    public DiscordNotificationSettings $settings;

    #[Validate(['boolean'])]
    public bool $discordEnabled = false;

    #[Validate(['required_if:discordEnabled,true', 'nullable', new SafeWebhookUrl])]
    public ?string $discordWebhookUrl = null;

    #[Validate(['boolean'])]
    public bool $deploymentSuccessDiscordNotifications = false;

    #[Validate(['boolean'])]
    public bool $deploymentFailureDiscordNotifications = true;

    #[Validate(['boolean'])]
    public bool $statusChangeDiscordNotifications = false;

    #[Validate(['boolean'])]
    public bool $restartLimitReachedDiscordNotifications = true;

    #[Validate(['boolean'])]
    public bool $backupSuccessDiscordNotifications = false;

    #[Validate(['boolean'])]
    public bool $backupFailureDiscordNotifications = true;

    #[Validate(['boolean'])]
    public bool $scheduledTaskSuccessDiscordNotifications = false;

    #[Validate(['boolean'])]
    public bool $scheduledTaskFailureDiscordNotifications = true;

    #[Validate(['boolean'])]
    public bool $dockerCleanupSuccessDiscordNotifications = false;

    #[Validate(['boolean'])]
    public bool $dockerCleanupFailureDiscordNotifications = true;

    #[Validate(['boolean'])]
    public bool $serverDiskUsageDiscordNotifications = true;

    #[Validate(['boolean'])]
    public bool $serverReachableDiscordNotifications = false;

    #[Validate(['boolean'])]
    public bool $serverUnreachableDiscordNotifications = true;

    #[Validate(['boolean'])]
    public bool $serverPatchDiscordNotifications = false;

    #[Validate(['boolean'])]
    public bool $serverAutoUpdateDiscordNotifications = true;

    #[Validate(['boolean'])]
    public bool $traefikOutdatedDiscordNotifications = true;

    #[Validate(['boolean'])]
    public bool $imageVulnerabilitiesDiscordNotifications = false;

    #[Validate(['boolean'])]
    public bool $discordPingEnabled = true;

    #[Validate(['nullable', 'string', 'max:500'])]
    public ?string $discordPingText = null;

    public function mount()
    {
        try {
            $this->team = auth()->user()->currentTeam();
            $this->settings = $this->team->discordNotificationSettings;
            $this->authorize('view', $this->settings);
            $this->syncData();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    private function syncData(bool $toModel = false): void
    {
        if ($toModel) {
            $this->validate();
            $this->settings->discord_enabled = $this->discordEnabled;
            $this->settings->discord_webhook_url = $this->discordWebhookUrl;

            $this->settings->deployment_success_discord_notifications = $this->deploymentSuccessDiscordNotifications;
            $this->settings->deployment_failure_discord_notifications = $this->deploymentFailureDiscordNotifications;
            $this->settings->status_change_discord_notifications = $this->statusChangeDiscordNotifications;
            $this->settings->restart_limit_reached_discord_notifications = $this->restartLimitReachedDiscordNotifications;
            $this->settings->backup_success_discord_notifications = $this->backupSuccessDiscordNotifications;
            $this->settings->backup_failure_discord_notifications = $this->backupFailureDiscordNotifications;
            $this->settings->scheduled_task_success_discord_notifications = $this->scheduledTaskSuccessDiscordNotifications;
            $this->settings->scheduled_task_failure_discord_notifications = $this->scheduledTaskFailureDiscordNotifications;
            $this->settings->docker_cleanup_success_discord_notifications = $this->dockerCleanupSuccessDiscordNotifications;
            $this->settings->docker_cleanup_failure_discord_notifications = $this->dockerCleanupFailureDiscordNotifications;
            $this->settings->server_disk_usage_discord_notifications = $this->serverDiskUsageDiscordNotifications;
            $this->settings->server_reachable_discord_notifications = $this->serverReachableDiscordNotifications;
            $this->settings->server_unreachable_discord_notifications = $this->serverUnreachableDiscordNotifications;
            $this->settings->server_patch_discord_notifications = $this->serverPatchDiscordNotifications;
            $this->settings->server_auto_update_discord_notifications = $this->serverAutoUpdateDiscordNotifications;
            $this->settings->traefik_outdated_discord_notifications = $this->traefikOutdatedDiscordNotifications;
            $this->settings->image_vulnerabilities_discord_notifications = $this->imageVulnerabilitiesDiscordNotifications;

            $this->settings->discord_ping_enabled = $this->discordPingEnabled;
            $this->settings->discord_ping_text = $this->discordPingText;

            $changedFields = array_keys($this->settings->getDirty());
            $this->settings->save();
            $this->auditNotificationSettings($changedFields);
            refreshSession();
        } else {
            $this->discordEnabled = $this->settings->discord_enabled;
            $this->discordWebhookUrl = auth()->user()->can('update', $this->settings)
                ? $this->settings->discord_webhook_url
                : null;

            $this->deploymentSuccessDiscordNotifications = $this->settings->deployment_success_discord_notifications;
            $this->deploymentFailureDiscordNotifications = $this->settings->deployment_failure_discord_notifications;
            $this->statusChangeDiscordNotifications = $this->settings->status_change_discord_notifications;
            $this->restartLimitReachedDiscordNotifications = $this->settings->restart_limit_reached_discord_notifications;
            $this->backupSuccessDiscordNotifications = $this->settings->backup_success_discord_notifications;
            $this->backupFailureDiscordNotifications = $this->settings->backup_failure_discord_notifications;
            $this->scheduledTaskSuccessDiscordNotifications = $this->settings->scheduled_task_success_discord_notifications;
            $this->scheduledTaskFailureDiscordNotifications = $this->settings->scheduled_task_failure_discord_notifications;
            $this->dockerCleanupSuccessDiscordNotifications = $this->settings->docker_cleanup_success_discord_notifications;
            $this->dockerCleanupFailureDiscordNotifications = $this->settings->docker_cleanup_failure_discord_notifications;
            $this->serverDiskUsageDiscordNotifications = $this->settings->server_disk_usage_discord_notifications;
            $this->serverReachableDiscordNotifications = $this->settings->server_reachable_discord_notifications;
            $this->serverUnreachableDiscordNotifications = $this->settings->server_unreachable_discord_notifications;
            $this->serverPatchDiscordNotifications = $this->settings->server_patch_discord_notifications;
            $this->serverAutoUpdateDiscordNotifications = $this->settings->server_auto_update_discord_notifications;
            $this->traefikOutdatedDiscordNotifications = $this->settings->traefik_outdated_discord_notifications;
            $this->imageVulnerabilitiesDiscordNotifications = $this->settings->image_vulnerabilities_discord_notifications;

            $this->discordPingEnabled = $this->settings->discord_ping_enabled;
            $this->discordPingText = $this->settings->discord_ping_text;
        }
    }

    public function instantSaveDiscordPingEnabled()
    {
        try {
            $this->validate([
                'discordPingEnabled' => 'required',
            ]);
            $this->saveModel();
        } catch (\Throwable $e) {
            $this->discordPingEnabled = (bool) $this->settings->refresh()->discord_ping_enabled;

            return handleError($e, $this);
        }
    }

    public function instantSaveDiscordEnabled()
    {
        try {
            $this->validate([
                'discordWebhookUrl' => 'required',
            ], [
                'discordWebhookUrl.required' => 'Discord Webhook URL is required.',
            ]);
            $this->saveModel();
        } catch (\Throwable $e) {
            $this->discordEnabled = (bool) $this->settings->refresh()->discord_enabled;

            return handleError($e, $this);
        }
    }

    public function toggleDiscordEnabled(): void
    {
        try {
            $this->resetErrorBag();

            if ($this->discordEnabled) {
                $this->discordEnabled = false;
            } else {
                $this->validate([
                    'discordWebhookUrl' => 'required',
                ], [
                    'discordWebhookUrl.required' => 'Discord Webhook URL is required.',
                ]);
                $this->discordEnabled = true;
            }

            $this->saveModel();
        } catch (\Throwable $e) {
            $this->syncData();

            handleError($e, $this);
        }
    }

    public function instantSave()
    {
        try {
            $this->authorize('update', $this->settings);
            $this->syncData(true);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function submit()
    {
        try {
            $this->resetErrorBag();
            $this->authorize('update', $this->settings);
            $this->syncData(true);
            $this->saveModel();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function saveModel()
    {
        $this->authorize('update', $this->settings);

        $this->syncData(true);
        refreshSession();
        $this->dispatch('success', 'Settings saved.');
    }

    public function sendTestNotification()
    {
        try {
            $this->authorize('sendTest', $this->settings);
            $this->throttleTestNotification('discord', function () {
                $this->team->notify(new Test(channel: 'discord'));
                $this->dispatch('success', 'Test notification sent.');
            });
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.notifications.discord');
    }

    private function auditNotificationSettings(array $changedFields): void
    {
        if ($changedFields !== []) {
            auditLog('ui.notifications.discord.updated', ['team_id' => $this->team->id, 'changed_fields' => $changedFields]);
        }
    }
}
