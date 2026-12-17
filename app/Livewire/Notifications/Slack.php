<?php

namespace App\Livewire\Notifications;

use App\Livewire\Notifications\Concerns\ThrottlesTestNotifications;
use App\Livewire\Notifications\Concerns\TogglesNotificationEvents;
use App\Models\SlackNotificationSettings;
use App\Models\Team;
use App\Notifications\Test;
use App\Rules\SafeWebhookUrl;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Slack extends Component
{
    use AuthorizesRequests, ThrottlesTestNotifications, TogglesNotificationEvents;

    protected $listeners = ['refresh' => '$refresh'];

    #[Locked]
    public Team $team;

    #[Locked]
    public SlackNotificationSettings $settings;

    #[Validate(['boolean'])]
    public bool $slackEnabled = false;

    #[Validate(['required_if:slackEnabled,true', 'nullable', new SafeWebhookUrl])]
    public ?string $slackWebhookUrl = null;

    #[Validate(['boolean'])]
    public bool $deploymentSuccessSlackNotifications = false;

    #[Validate(['boolean'])]
    public bool $deploymentFailureSlackNotifications = true;

    #[Validate(['boolean'])]
    public bool $statusChangeSlackNotifications = false;

    #[Validate(['boolean'])]
    public bool $restartLimitReachedSlackNotifications = true;

    #[Validate(['boolean'])]
    public bool $backupSuccessSlackNotifications = false;

    #[Validate(['boolean'])]
    public bool $backupFailureSlackNotifications = true;

    #[Validate(['boolean'])]
    public bool $scheduledTaskSuccessSlackNotifications = false;

    #[Validate(['boolean'])]
    public bool $scheduledTaskFailureSlackNotifications = true;

    #[Validate(['boolean'])]
    public bool $dockerCleanupSuccessSlackNotifications = false;

    #[Validate(['boolean'])]
    public bool $dockerCleanupFailureSlackNotifications = true;

    #[Validate(['boolean'])]
    public bool $serverDiskUsageSlackNotifications = true;

    #[Validate(['boolean'])]
    public bool $serverReachableSlackNotifications = false;

    #[Validate(['boolean'])]
    public bool $serverUnreachableSlackNotifications = true;

    #[Validate(['boolean'])]
    public bool $serverPatchSlackNotifications = false;

    #[Validate(['boolean'])]
    public bool $serverAutoUpdateSlackNotifications = true;

    #[Validate(['boolean'])]
    public bool $traefikOutdatedSlackNotifications = true;

    #[Validate(['boolean'])]
    public bool $imageVulnerabilitiesSlackNotifications = false;

    public function mount()
    {
        try {
            $this->team = auth()->user()->currentTeam();
            $this->settings = $this->team->slackNotificationSettings;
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
            $this->settings->slack_enabled = $this->slackEnabled;
            $this->settings->slack_webhook_url = $this->slackWebhookUrl;

            $this->settings->deployment_success_slack_notifications = $this->deploymentSuccessSlackNotifications;
            $this->settings->deployment_failure_slack_notifications = $this->deploymentFailureSlackNotifications;
            $this->settings->status_change_slack_notifications = $this->statusChangeSlackNotifications;
            $this->settings->restart_limit_reached_slack_notifications = $this->restartLimitReachedSlackNotifications;
            $this->settings->backup_success_slack_notifications = $this->backupSuccessSlackNotifications;
            $this->settings->backup_failure_slack_notifications = $this->backupFailureSlackNotifications;
            $this->settings->scheduled_task_success_slack_notifications = $this->scheduledTaskSuccessSlackNotifications;
            $this->settings->scheduled_task_failure_slack_notifications = $this->scheduledTaskFailureSlackNotifications;
            $this->settings->docker_cleanup_success_slack_notifications = $this->dockerCleanupSuccessSlackNotifications;
            $this->settings->docker_cleanup_failure_slack_notifications = $this->dockerCleanupFailureSlackNotifications;
            $this->settings->server_disk_usage_slack_notifications = $this->serverDiskUsageSlackNotifications;
            $this->settings->server_reachable_slack_notifications = $this->serverReachableSlackNotifications;
            $this->settings->server_unreachable_slack_notifications = $this->serverUnreachableSlackNotifications;
            $this->settings->server_patch_slack_notifications = $this->serverPatchSlackNotifications;
            $this->settings->server_auto_update_slack_notifications = $this->serverAutoUpdateSlackNotifications;
            $this->settings->traefik_outdated_slack_notifications = $this->traefikOutdatedSlackNotifications;
            $this->settings->image_vulnerabilities_slack_notifications = $this->imageVulnerabilitiesSlackNotifications;

            $changedFields = array_keys($this->settings->getDirty());
            $this->settings->save();
            $this->auditNotificationSettings($changedFields);
            refreshSession();
        } else {
            $this->slackEnabled = $this->settings->slack_enabled;
            $this->slackWebhookUrl = auth()->user()->can('update', $this->settings)
                ? $this->settings->slack_webhook_url
                : null;

            $this->deploymentSuccessSlackNotifications = $this->settings->deployment_success_slack_notifications;
            $this->deploymentFailureSlackNotifications = $this->settings->deployment_failure_slack_notifications;
            $this->statusChangeSlackNotifications = $this->settings->status_change_slack_notifications;
            $this->restartLimitReachedSlackNotifications = $this->settings->restart_limit_reached_slack_notifications;
            $this->backupSuccessSlackNotifications = $this->settings->backup_success_slack_notifications;
            $this->backupFailureSlackNotifications = $this->settings->backup_failure_slack_notifications;
            $this->scheduledTaskSuccessSlackNotifications = $this->settings->scheduled_task_success_slack_notifications;
            $this->scheduledTaskFailureSlackNotifications = $this->settings->scheduled_task_failure_slack_notifications;
            $this->dockerCleanupSuccessSlackNotifications = $this->settings->docker_cleanup_success_slack_notifications;
            $this->dockerCleanupFailureSlackNotifications = $this->settings->docker_cleanup_failure_slack_notifications;
            $this->serverDiskUsageSlackNotifications = $this->settings->server_disk_usage_slack_notifications;
            $this->serverReachableSlackNotifications = $this->settings->server_reachable_slack_notifications;
            $this->serverUnreachableSlackNotifications = $this->settings->server_unreachable_slack_notifications;
            $this->serverPatchSlackNotifications = $this->settings->server_patch_slack_notifications;
            $this->serverAutoUpdateSlackNotifications = $this->settings->server_auto_update_slack_notifications;
            $this->traefikOutdatedSlackNotifications = $this->settings->traefik_outdated_slack_notifications;
            $this->imageVulnerabilitiesSlackNotifications = $this->settings->image_vulnerabilities_slack_notifications;
        }
    }

    public function instantSaveSlackEnabled()
    {
        try {
            $this->validate([
                'slackWebhookUrl' => 'required',
            ], [
                'slackWebhookUrl.required' => 'Slack Webhook URL is required.',
            ]);
            $this->saveModel();
        } catch (\Throwable $e) {
            $this->slackEnabled = (bool) $this->settings->refresh()->slack_enabled;

            return handleError($e, $this);
        } finally {
            $this->dispatch('refresh');
        }
    }

    public function toggleSlackEnabled()
    {
        try {
            $this->resetErrorBag();

            if ($this->slackEnabled) {
                $this->slackEnabled = false;
            } else {
                $this->validate([
                    'slackWebhookUrl' => 'required',
                ], [
                    'slackWebhookUrl.required' => 'Slack Webhook URL is required.',
                ]);
                $this->slackEnabled = true;
            }

            $this->saveModel();
        } catch (\Throwable $e) {
            $this->syncData();

            return handleError($e, $this);
        } finally {
            $this->dispatch('refresh');
        }
    }

    public function instantSave()
    {
        try {
            $this->authorize('update', $this->settings);
            $this->syncData(true);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        } finally {
            $this->dispatch('refresh');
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
            $this->throttleTestNotification('slack', function () {
                $this->team->notify(new Test(channel: 'slack'));
                $this->dispatch('success', 'Test notification sent.');
            });
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.notifications.slack');
    }

    private function auditNotificationSettings(array $changedFields): void
    {
        if ($changedFields !== []) {
            auditLog('ui.notifications.slack.updated', ['team_id' => $this->team->id, 'changed_fields' => $changedFields]);
        }
    }
}
