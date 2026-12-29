<?php

namespace App\Actions\Server;

use App\Models\Server;
use App\Services\CoolifyUpgradeStatus;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Starts the upgrade of this Coolify instance after the response, from the upgrade button of the page shell.
 * The Livewire button (App\Livewire\Upgrade::upgrade()) and Web\UpgradeController::start() use this action.
 * The caller authorizes the user (instance admin).
 */
class StartCoolifyUpgrade
{
    use AsAction;

    public function handle(string $latestVersion): void
    {
        // Before the response, because the dialog asks for the status right after it.
        try {
            if ($server = Server::find(0)) {
                CoolifyUpgradeStatus::clearError($server);
            }
        } catch (\Throwable $e) {
            report($e);
        }

        dispatch(function () {
            try {
                UpdateCoolify::run(manual_update: true);
            } catch (\Throwable $e) {
                report($e);
                try {
                    CoolifyUpgradeStatus::writeError(Server::findOrFail(0), $e->getMessage());
                } catch (\Throwable $statusException) {
                    report($statusException);
                }
            }
        })->afterResponse();

        auditLog('ui.instance.upgrade_started', [
            'team_id' => null,
            'resource' => 'instance',
            'from_version' => config('constants.coolify.version'),
            'to_version' => $latestVersion,
        ]);
    }
}
