<?php

namespace App\Livewire\Notifications;

use App\Jobs\SendMessageToTelegramJob;
use App\Livewire\Notifications\Concerns\ThrottlesTestNotifications;
use App\Livewire\Notifications\Concerns\TogglesNotificationEvents;
use App\Models\Team;
use App\Models\TelegramNotificationSettings;
use App\Notifications\Test;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Telegram extends Component
{
    use AuthorizesRequests, ThrottlesTestNotifications, TogglesNotificationEvents;

    protected $listeners = ['refresh' => '$refresh'];

    #[Locked]
    public Team $team;

    #[Locked]
    public TelegramNotificationSettings $settings;

    #[Validate(['boolean'])]
    public bool $telegramEnabled = false;

    #[Validate(['required_if:telegramEnabled,true', 'nullable', 'string'])]
    public ?string $telegramToken = null;

    #[Validate(['required_if:telegramEnabled,true', 'nullable', 'string'])]
    public ?string $telegramChatId = null;

    #[Validate(['boolean'])]
    public bool $deploymentSuccessTelegramNotifications = false;

    #[Validate(['boolean'])]
    public bool $deploymentFailureTelegramNotifications = true;

    #[Validate(['boolean'])]
    public bool $statusChangeTelegramNotifications = false;

    #[Validate(['boolean'])]
    public bool $restartLimitReachedTelegramNotifications = true;

    #[Validate(['boolean'])]
    public bool $backupSuccessTelegramNotifications = false;

    #[Validate(['boolean'])]
    public bool $backupFailureTelegramNotifications = true;

    #[Validate(['boolean'])]
    public bool $scheduledTaskSuccessTelegramNotifications = false;

    #[Validate(['boolean'])]
    public bool $scheduledTaskFailureTelegramNotifications = true;

    #[Validate(['boolean'])]
    public bool $dockerCleanupSuccessTelegramNotifications = false;

    #[Validate(['boolean'])]
    public bool $dockerCleanupFailureTelegramNotifications = true;

    #[Validate(['boolean'])]
    public bool $serverDiskUsageTelegramNotifications = true;

    #[Validate(['boolean'])]
    public bool $serverReachableTelegramNotifications = false;

    #[Validate(['boolean'])]
    public bool $serverUnreachableTelegramNotifications = true;

    #[Validate(['boolean'])]
    public bool $serverPatchTelegramNotifications = false;

    #[Validate(['boolean'])]
    public bool $serverAutoUpdateTelegramNotifications = true;

    #[Validate(['boolean'])]
    public bool $traefikOutdatedTelegramNotifications = true;

    #[Validate(['boolean'])]
    public bool $imageVulnerabilitiesTelegramNotifications = false;

    #[Validate(['nullable', 'string'])]
    public ?string $telegramNotificationsDeploymentSuccessThreadId = null;

    #[Validate(['nullable', 'string'])]
    public ?string $telegramNotificationsDeploymentFailureThreadId = null;

    #[Validate(['nullable', 'string'])]
    public ?string $telegramNotificationsStatusChangeThreadId = null;

    #[Validate(['nullable', 'string', 'max:255'])]
    public ?string $telegramNotificationsRestartLimitReachedThreadId = null;

    #[Validate(['nullable', 'string'])]
    public ?string $telegramNotificationsBackupSuccessThreadId = null;

    #[Validate(['nullable', 'string'])]
    public ?string $telegramNotificationsBackupFailureThreadId = null;

    #[Validate(['nullable', 'string'])]
    public ?string $telegramNotificationsScheduledTaskSuccessThreadId = null;

    #[Validate(['nullable', 'string'])]
    public ?string $telegramNotificationsScheduledTaskFailureThreadId = null;

    #[Validate(['nullable', 'string'])]
    public ?string $telegramNotificationsDockerCleanupSuccessThreadId = null;

    #[Validate(['nullable', 'string'])]
    public ?string $telegramNotificationsDockerCleanupFailureThreadId = null;

    #[Validate(['nullable', 'string'])]
    public ?string $telegramNotificationsServerDiskUsageThreadId = null;

    #[Validate(['nullable', 'string'])]
    public ?string $telegramNotificationsServerReachableThreadId = null;

    #[Validate(['nullable', 'string'])]
    public ?string $telegramNotificationsServerUnreachableThreadId = null;

    #[Validate(['nullable', 'string'])]
    public ?string $telegramNotificationsServerPatchThreadId = null;

    #[Validate(['nullable', 'string'])]
    public ?string $telegramNotificationsServerAutoUpdateThreadId = null;

    #[Validate(['nullable', 'string'])]
    public ?string $telegramNotificationsTraefikOutdatedThreadId = null;

    #[Validate(['nullable', 'string', 'max:255'])]
    public ?string $telegramNotificationsImageVulnerabilitiesThreadId = null;

    public function mount()
    {
        try {
            $this->team = auth()->user()->currentTeam();
            $this->settings = $this->team->telegramNotificationSettings;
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
            $this->settings->telegram_enabled = $this->telegramEnabled;
            $this->settings->telegram_token = $this->telegramToken;
            $this->settings->telegram_chat_id = $this->telegramChatId;

            $this->settings->deployment_success_telegram_notifications = $this->deploymentSuccessTelegramNotifications;
            $this->settings->deployment_failure_telegram_notifications = $this->deploymentFailureTelegramNotifications;
            $this->settings->status_change_telegram_notifications = $this->statusChangeTelegramNotifications;
            $this->settings->restart_limit_reached_telegram_notifications = $this->restartLimitReachedTelegramNotifications;
            $this->settings->backup_success_telegram_notifications = $this->backupSuccessTelegramNotifications;
            $this->settings->backup_failure_telegram_notifications = $this->backupFailureTelegramNotifications;
            $this->settings->scheduled_task_success_telegram_notifications = $this->scheduledTaskSuccessTelegramNotifications;
            $this->settings->scheduled_task_failure_telegram_notifications = $this->scheduledTaskFailureTelegramNotifications;
            $this->settings->docker_cleanup_success_telegram_notifications = $this->dockerCleanupSuccessTelegramNotifications;
            $this->settings->docker_cleanup_failure_telegram_notifications = $this->dockerCleanupFailureTelegramNotifications;
            $this->settings->server_disk_usage_telegram_notifications = $this->serverDiskUsageTelegramNotifications;
            $this->settings->server_reachable_telegram_notifications = $this->serverReachableTelegramNotifications;
            $this->settings->server_unreachable_telegram_notifications = $this->serverUnreachableTelegramNotifications;
            $this->settings->server_patch_telegram_notifications = $this->serverPatchTelegramNotifications;
            $this->settings->server_auto_update_telegram_notifications = $this->serverAutoUpdateTelegramNotifications;
            $this->settings->traefik_outdated_telegram_notifications = $this->traefikOutdatedTelegramNotifications;
            $this->settings->image_vulnerabilities_telegram_notifications = $this->imageVulnerabilitiesTelegramNotifications;

            $this->settings->telegram_notifications_deployment_success_thread_id = $this->telegramNotificationsDeploymentSuccessThreadId;
            $this->settings->telegram_notifications_deployment_failure_thread_id = $this->telegramNotificationsDeploymentFailureThreadId;
            $this->settings->telegram_notifications_status_change_thread_id = $this->telegramNotificationsStatusChangeThreadId;
            $this->settings->telegram_notifications_restart_limit_reached_thread_id = $this->telegramNotificationsRestartLimitReachedThreadId;
            $this->settings->telegram_notifications_backup_success_thread_id = $this->telegramNotificationsBackupSuccessThreadId;
            $this->settings->telegram_notifications_backup_failure_thread_id = $this->telegramNotificationsBackupFailureThreadId;
            $this->settings->telegram_notifications_scheduled_task_success_thread_id = $this->telegramNotificationsScheduledTaskSuccessThreadId;
            $this->settings->telegram_notifications_scheduled_task_failure_thread_id = $this->telegramNotificationsScheduledTaskFailureThreadId;
            $this->settings->telegram_notifications_docker_cleanup_success_thread_id = $this->telegramNotificationsDockerCleanupSuccessThreadId;
            $this->settings->telegram_notifications_docker_cleanup_failure_thread_id = $this->telegramNotificationsDockerCleanupFailureThreadId;
            $this->settings->telegram_notifications_server_disk_usage_thread_id = $this->telegramNotificationsServerDiskUsageThreadId;
            $this->settings->telegram_notifications_server_reachable_thread_id = $this->telegramNotificationsServerReachableThreadId;
            $this->settings->telegram_notifications_server_unreachable_thread_id = $this->telegramNotificationsServerUnreachableThreadId;
            $this->settings->telegram_notifications_server_patch_thread_id = $this->telegramNotificationsServerPatchThreadId;
            $this->settings->telegram_notifications_server_auto_update_thread_id = $this->telegramNotificationsServerAutoUpdateThreadId;
            $this->settings->telegram_notifications_traefik_outdated_thread_id = $this->telegramNotificationsTraefikOutdatedThreadId;
            $this->settings->telegram_notifications_image_vulnerabilities_thread_id = $this->telegramNotificationsImageVulnerabilitiesThreadId;

            $changedFields = array_keys($this->settings->getDirty());
            $this->settings->save();
            $this->auditNotificationSettings($changedFields);
        } else {
            $this->telegramEnabled = $this->settings->telegram_enabled;
            if (auth()->user()->can('update', $this->settings)) {
                $this->telegramToken = $this->settings->telegram_token;
                $this->telegramChatId = $this->settings->telegram_chat_id;
                $this->telegramNotificationsDeploymentSuccessThreadId = $this->settings->telegram_notifications_deployment_success_thread_id;
                $this->telegramNotificationsDeploymentFailureThreadId = $this->settings->telegram_notifications_deployment_failure_thread_id;
                $this->telegramNotificationsStatusChangeThreadId = $this->settings->telegram_notifications_status_change_thread_id;
                $this->telegramNotificationsRestartLimitReachedThreadId = $this->settings->telegram_notifications_restart_limit_reached_thread_id;
                $this->telegramNotificationsBackupSuccessThreadId = $this->settings->telegram_notifications_backup_success_thread_id;
                $this->telegramNotificationsBackupFailureThreadId = $this->settings->telegram_notifications_backup_failure_thread_id;
                $this->telegramNotificationsScheduledTaskSuccessThreadId = $this->settings->telegram_notifications_scheduled_task_success_thread_id;
                $this->telegramNotificationsScheduledTaskFailureThreadId = $this->settings->telegram_notifications_scheduled_task_failure_thread_id;
                $this->telegramNotificationsDockerCleanupSuccessThreadId = $this->settings->telegram_notifications_docker_cleanup_success_thread_id;
                $this->telegramNotificationsDockerCleanupFailureThreadId = $this->settings->telegram_notifications_docker_cleanup_failure_thread_id;
                $this->telegramNotificationsServerDiskUsageThreadId = $this->settings->telegram_notifications_server_disk_usage_thread_id;
                $this->telegramNotificationsServerReachableThreadId = $this->settings->telegram_notifications_server_reachable_thread_id;
                $this->telegramNotificationsServerUnreachableThreadId = $this->settings->telegram_notifications_server_unreachable_thread_id;
                $this->telegramNotificationsServerPatchThreadId = $this->settings->telegram_notifications_server_patch_thread_id;
                $this->telegramNotificationsServerAutoUpdateThreadId = $this->settings->telegram_notifications_server_auto_update_thread_id;
                $this->telegramNotificationsTraefikOutdatedThreadId = $this->settings->telegram_notifications_traefik_outdated_thread_id;
                $this->telegramNotificationsImageVulnerabilitiesThreadId = $this->settings->telegram_notifications_image_vulnerabilities_thread_id;
            } else {
                $this->telegramToken = null;
                $this->telegramChatId = null;
            }

            $this->deploymentSuccessTelegramNotifications = $this->settings->deployment_success_telegram_notifications;
            $this->deploymentFailureTelegramNotifications = $this->settings->deployment_failure_telegram_notifications;
            $this->statusChangeTelegramNotifications = $this->settings->status_change_telegram_notifications;
            $this->restartLimitReachedTelegramNotifications = $this->settings->restart_limit_reached_telegram_notifications;
            $this->backupSuccessTelegramNotifications = $this->settings->backup_success_telegram_notifications;
            $this->backupFailureTelegramNotifications = $this->settings->backup_failure_telegram_notifications;
            $this->scheduledTaskSuccessTelegramNotifications = $this->settings->scheduled_task_success_telegram_notifications;
            $this->scheduledTaskFailureTelegramNotifications = $this->settings->scheduled_task_failure_telegram_notifications;
            $this->dockerCleanupSuccessTelegramNotifications = $this->settings->docker_cleanup_success_telegram_notifications;
            $this->dockerCleanupFailureTelegramNotifications = $this->settings->docker_cleanup_failure_telegram_notifications;
            $this->serverDiskUsageTelegramNotifications = $this->settings->server_disk_usage_telegram_notifications;
            $this->serverReachableTelegramNotifications = $this->settings->server_reachable_telegram_notifications;
            $this->serverUnreachableTelegramNotifications = $this->settings->server_unreachable_telegram_notifications;
            $this->serverPatchTelegramNotifications = $this->settings->server_patch_telegram_notifications;
            $this->serverAutoUpdateTelegramNotifications = $this->settings->server_auto_update_telegram_notifications;
            $this->traefikOutdatedTelegramNotifications = $this->settings->traefik_outdated_telegram_notifications;
            $this->imageVulnerabilitiesTelegramNotifications = $this->settings->image_vulnerabilities_telegram_notifications;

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

    public function instantSaveTelegramEnabled()
    {
        try {
            $this->validate([
                'telegramToken' => 'required',
                'telegramChatId' => 'required',
            ], [
                'telegramToken.required' => 'Telegram Token is required.',
                'telegramChatId.required' => 'Telegram Chat ID is required.',
            ]);
            $this->saveModel();
        } catch (\Throwable $e) {
            $this->telegramEnabled = (bool) $this->settings->refresh()->telegram_enabled;

            return handleError($e, $this);
        } finally {
            $this->dispatch('refresh');
        }
    }

    public function toggleTelegramEnabled(): void
    {
        try {
            $this->resetErrorBag();

            if ($this->telegramEnabled) {
                $this->telegramEnabled = false;
            } else {
                $this->validate([
                    'telegramToken' => 'required',
                    'telegramChatId' => 'required',
                ], [
                    'telegramToken.required' => 'Telegram Token is required.',
                    'telegramChatId.required' => 'Telegram Chat ID is required.',
                ]);
                $this->telegramEnabled = true;
            }

            $this->saveModel();
        } catch (\Throwable $e) {
            $this->syncData();

            handleError($e, $this);
        } finally {
            $this->dispatch('refresh');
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

            $this->throttleTestNotification('telegram', function () {
                // Send synchronously so that the user sees the error from Telegram (a queued test always "succeeds").
                $message = (new Test(channel: 'telegram'))->toTelegram();
                $response = (new SendMessageToTelegramJob(
                    text: $message['message'],
                    buttons: $message['buttons'],
                    token: (string) $this->settings->telegram_token,
                    chatId: (string) $this->settings->telegram_chat_id,
                ))->sendMessage();

                if ($response->failed()) {
                    $reason = in_array($response->status(), [401, 404], true)
                        ? 'The Bot API token is not valid. Copy it again from @BotFather.'
                        : ($response->json('description') ?? "HTTP {$response->status()}");
                    $this->dispatch('error', 'Telegram rejected the test notification.', e($reason));

                    return;
                }

                $this->dispatch('success', 'Test notification sent.');
            });
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.notifications.telegram');
    }

    private function auditNotificationSettings(array $changedFields): void
    {
        if ($changedFields !== []) {
            auditLog('ui.notifications.telegram.updated', ['team_id' => $this->team->id, 'changed_fields' => $changedFields]);
        }
    }
}
