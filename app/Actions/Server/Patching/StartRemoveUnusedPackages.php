<?php

namespace App\Actions\Server\Patching;

use App\Actions\Server\RemoveUnusedPackages;
use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;
use Spatie\Activitylog\Models\Activity;

/**
 * Removes packages that nothing needs anymore and old kernels (apt autoremove or the equivalent), with the package
 * manager of the last patch check. The caller authorizes `update` on the server.
 */
class StartRemoveUnusedPackages
{
    use AsAction;

    /**
     * @throws PackageActionRefused with the message for the user
     */
    public function handle(Server $server): Activity
    {
        ServerPatching::ensureManagedHere($server);
        $packageManager = data_get($server->settings->patch_check_result, 'package_manager');
        $activity = RemoveUnusedPackages::run($server, $packageManager);
        if (is_array($activity)) {
            throw new PackageActionRefused($activity['error']);
        }
        ServerPatching::audit($server, 'packages_update_requested', [
            'packages' => 'unused',
            'package_manager' => $packageManager,
            'activity_id' => $activity->id,
        ]);

        return $activity;
    }
}
