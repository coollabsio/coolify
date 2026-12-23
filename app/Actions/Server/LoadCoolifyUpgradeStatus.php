<?php

namespace App\Actions\Server;

use App\Models\Server;
use App\Services\CoolifyUpgradeStatus;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The progress of a running upgrade (the status file of scripts/upgrade.sh on the localhost server), which the
 * upgrade dialog of the page shell polls. The Livewire button (App\Livewire\Upgrade::getUpgradeStatus()) and
 * Web\UpgradeController::status() use this action.
 */
class LoadCoolifyUpgradeStatus
{
    use AsAction;

    /**
     * @return array{status: string, step?: int, message?: string, running_version?: string, target_version?: string}
     */
    public function handle(string $targetVersion = ''): array
    {
        // Only root team members can view upgrade status
        if (auth()->user()?->currentTeam()?->id !== 0) {
            return ['status' => 'none'];
        }

        $server = Server::find(0);
        if (! $server) {
            return ['status' => 'none'];
        }

        $statusFile = CoolifyUpgradeStatus::FILE;

        try {
            $content = instant_remote_process(
                ["cat {$statusFile} 2>/dev/null || echo ''"],
                $server,
                false
            );
            $content = trim($content ?? '');
        } catch (\Throwable $e) {
            return ['status' => 'none'];
        }

        return CoolifyUpgradeStatus::fromFile(
            content: $content,
            // The version of the container that answers, not the version of the page: after the restart, that is still the old version.
            runningVersion: (string) config('constants.coolify.version'),
            targetVersion: $targetVersion !== '' ? $targetVersion : get_latest_version_of_coolify(),
        );
    }
}
