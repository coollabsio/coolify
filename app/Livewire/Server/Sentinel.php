<?php

namespace App\Livewire\Server;

use App\Actions\Server\RunSentinelCommand;
use App\Actions\Server\UpdateSentinelSettings;
use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Sentinel extends Component
{
    use AuthorizesRequests;

    public Server $server;

    public bool $isMetricsEnabled;

    #[Validate(['required', 'string', 'max:500', 'regex:/\A[a-zA-Z0-9._\-+=\/]+\z/'])]
    public string $sentinelToken;

    public ?string $sentinelUpdatedAt = null;

    public string $sentinelStatus = 'out_of_sync';

    public ?int $sentinelRestartRequestedAt = null;

    #[Validate(['nullable', 'url'])]
    public ?string $sentinelCustomUrl = null;

    public bool $isSentinelDebugEnabled;

    public bool $isContainerLogArchiveEnabled = true;

    public bool $isSentinelPullEnabled = false;

    public ?string $sentinelCustomDockerImage = null;

    #[Validate(['required', 'integer', 'min:1', 'max:1024'])]
    public int|string $logArchiveMaxFileMb;

    #[Validate(['required', 'integer', 'min:1', 'max:102400'])]
    public int|string $logArchiveMaxTotalMb;

    #[Validate(['required', 'integer', 'min:1', 'max:365'])]
    public int|string $logArchiveRetentionDays;

    public function getListeners()
    {
        $teamId = $this->server->team_id ?? auth()->user()->currentTeam()->id;

        return [
            "echo-private:team.{$teamId},SentinelRestarted" => 'handleSentinelRestarted',
            "echo-private:team.{$teamId},SentinelSynchronized" => 'handleSentinelSynchronized',
        ];
    }

    public function mount()
    {
        $this->authorize('viewSentinel', $this->server);
        $this->syncData();
    }

    /**
     * @return array<int, string> Names of the settings that changed when saving to the model.
     */
    private function syncData(bool $toModel = false): array
    {
        if ($toModel) {
            $this->validate();

            return UpdateSentinelSettings::run($this->server, [
                'isMetricsEnabled' => $this->isMetricsEnabled,
                'sentinelToken' => $this->sentinelToken,
                'sentinelCustomUrl' => $this->sentinelCustomUrl,
                'isSentinelDebugEnabled' => $this->isSentinelDebugEnabled,
                'isContainerLogArchiveEnabled' => $this->isContainerLogArchiveEnabled,
                'logArchiveMaxFileMb' => $this->logArchiveMaxFileMb,
                'logArchiveMaxTotalMb' => $this->logArchiveMaxTotalMb,
                'logArchiveRetentionDays' => $this->logArchiveRetentionDays,
                'isSentinelPullEnabled' => $this->isSentinelPullEnabled,
            ]);
        } else {
            $this->isMetricsEnabled = $this->server->settings->is_metrics_enabled;
            $this->sentinelToken = $this->server->settings->sentinel_token;
            $this->sentinelCustomUrl = $this->server->settings->sentinel_custom_url;
            $this->isSentinelDebugEnabled = $this->server->settings->is_sentinel_debug_enabled;
            $this->isContainerLogArchiveEnabled = $this->server->settings->is_container_log_archive_enabled;
            $this->logArchiveMaxFileMb = $this->server->settings->log_archive_max_file_mb;
            $this->logArchiveMaxTotalMb = $this->server->settings->log_archive_max_total_mb;
            $this->logArchiveRetentionDays = $this->server->settings->log_archive_retention_days;
            $this->isSentinelPullEnabled = $this->server->settings->is_sentinel_pull_enabled;
            $this->sentinelUpdatedAt = $this->server->sentinel_updated_at;
            $this->sentinelStatus = $this->server->sentinelStatus();
        }

        return [];
    }

    public function handleSentinelRestarted($event)
    {
        if ($event['serverUuid'] === $this->server->uuid) {
            $this->server->refresh();
            // Only refresh display-only state; never re-sync text-input properties
            // (would clobber any unsaved typing — see coolify#6062 / #6354 / #9695).
            $this->sentinelUpdatedAt = $this->server->sentinel_updated_at;
            $this->sentinelStatus = $this->server->sentinelStatus();
            $this->sentinelRestartRequestedAt = null;
            $this->dispatch('success', 'Sentinel has been restarted successfully.');
        }
    }

    public function handleSentinelSynchronized($event): void
    {
        if ($event['serverUuid'] === $this->server->uuid) {
            $this->server->refresh();
            $this->sentinelUpdatedAt = $this->server->sentinel_updated_at;
            $this->sentinelStatus = 'in_sync';
            $this->sentinelRestartRequestedAt = null;
        }
    }

    public function refreshSentinelStatus(): void
    {
        if ($this->sentinelStatus === 'restarting'
            && $this->sentinelRestartRequestedAt !== null
            && $this->sentinelRestartRequestedAt > now()->subSeconds($this->server->firstSentinelReportTimeoutSeconds())->timestamp) {
            return;
        }

        $this->server->refresh();
        $this->sentinelUpdatedAt = $this->server->sentinel_updated_at;
        $this->sentinelStatus = $this->server->sentinelStatus();
    }

    private function setSentinelRestarting(): void
    {
        $this->sentinelStatus = 'restarting';
        $this->sentinelRestartRequestedAt = now()->timestamp;
        $this->dispatch(
            'sentinel-status-changed',
            outOfSync: false,
            expiresInMilliseconds: $this->server->firstSentinelReportTimeoutSeconds() * 1000,
        );
        $this->dispatch('sentinel-restart-requested');
    }

    public function restartSentinel()
    {
        try {
            $this->authorize('manageSentinel', $this->server);
            if ($reason = $this->server->sentinelUnavailableReason()) {
                $this->dispatch('error', $reason);

                return;
            }

            $this->setSentinelRestarting();
            RunSentinelCommand::run($this->server, RunSentinelCommand::RESTART, $this->sentinelCustomDockerImage);
            $this->dispatch('info', 'Restarting Sentinel.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function regenerateSentinelToken()
    {
        try {
            $this->authorize('manageSentinel', $this->server);
            $this->setSentinelRestarting();
            RunSentinelCommand::run($this->server, RunSentinelCommand::REGENERATE_TOKEN);
            $this->dispatch('success', 'Token regenerated. Restarting Sentinel.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function restoreDefaultConfiguration(?string $password = null): void
    {
        try {
            $this->authorize('manageSentinel', $this->server);

            RunSentinelCommand::run($this->server, RunSentinelCommand::RESTORE_DEFAULTS, beforeRestart: function (): void {
                $this->sentinelCustomDockerImage = null;
                $this->syncData();
                $this->dispatch('sentinel-defaults-restored');
                $this->setSentinelRestarting();
            });
            $this->dispatch('success', 'Default Sentinel configuration restored. Restarting Sentinel.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    /**
     * Turns Sentinel on or off on a build server. Saving the setting starts or stops Sentinel (ServerSetting::booted()).
     */
    public function toggleBuildServerSentinel(): void
    {
        try {
            $this->authorize('manageSentinel', $this->server);
            $enabled = RunSentinelCommand::toggleBuildServer($this->server);
            $this->isMetricsEnabled = $this->server->settings->is_metrics_enabled;
            $this->isSentinelDebugEnabled = $this->server->settings->is_sentinel_debug_enabled;
            if ($enabled) {
                $this->setSentinelRestarting();
                $this->dispatch('success', 'Sentinel turned on. Starting Sentinel.');
            } else {
                $this->refreshSentinelStatus();
                $this->dispatch('sentinel-status-changed', outOfSync: false, expiresInMilliseconds: null);
                $this->dispatch('success', 'Sentinel turned off. Stopping Sentinel.');
            }
            $this->dispatch('refreshServerShow');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->server);
            $this->setSentinelRestarting();
            $changedFields = $this->syncData(true);
            auditLog('ui.server.sentinel.updated', $this->auditContext([
                'changed_fields' => $changedFields,
            ]));
            $this->dispatch('success', 'Sentinel settings updated. Restarting Sentinel.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function instantSave()
    {
        try {
            $this->authorize('update', $this->server);
            $changedFields = $this->syncData(true);
            if ($changedFields === []) {
                return;
            }
            auditLog('ui.server.sentinel.updated', $this->auditContext([
                'changed_fields' => $changedFields,
            ]));
            // Saving the setting restarts Sentinel (ServerSetting::booted()).
            $this->setSentinelRestarting();
            $this->dispatch('info', 'Restarting Sentinel.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Sentinel sends its token in the Authorization header of every push. Over plain HTTP the token
     * is readable on the network. Only the known local internal endpoint stays on the coolify Docker network.
     * In pull mode Sentinel does not push, so the URL is not used.
     */
    public function isPushUrlInsecure(): bool
    {
        if ($this->isSentinelPullEnabled || ($this->server->isLocalhost() && $this->sentinelCustomUrl === 'http://coolify:8080') || ! str_starts_with(strtolower((string) $this->sentinelCustomUrl), 'http://')) {
            return false;
        }

        return true;
    }

    public function render()
    {
        return view('livewire.server.sentinel');
    }

    private function auditContext(array $context = []): array
    {
        return array_merge([
            'team_id' => $this->server->team_id,
            'server_uuid' => $this->server->uuid,
            'server_name' => $this->server->name,
        ], $context);
    }
}
