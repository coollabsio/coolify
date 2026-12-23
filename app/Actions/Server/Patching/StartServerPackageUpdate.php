<?php

namespace App\Actions\Server\Patching;

use App\Actions\Server\UpdatePackage;
use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;
use Spatie\Activitylog\Models\Activity;

/**
 * Starts a package update from the saved result of the last patch check (ManagesServerPackageUpdates::runUpdate()
 * and Web\Server\ServerSecurityPatchesController). The caller authorizes `update` on the server.
 */
class StartServerPackageUpdate
{
    use AsAction;

    /**
     * @param  list<string>  $packages
     *
     * @throws PackageActionRefused with the message for the user
     */
    public function handle(Server $server, bool $all = false, array $packages = []): Activity
    {
        ServerPatching::ensureManagedHere($server);
        $savedResult = $server->settings->patch_check_result;
        $packageManager = data_get($savedResult, 'package_manager');
        $osId = data_get($savedResult, 'osId');
        if (! $packageManager || ! $osId) {
            throw new PackageActionRefused('Run "Check for updates" first.');
        }

        $activity = UpdatePackage::run(server: $server, osId: $osId, packages: $packages, packageManager: $packageManager, all: $all);
        if (is_array($activity)) {
            throw new PackageActionRefused($activity['error'] ?? 'Something went wrong.');
        }
        ServerPatching::audit($server, 'packages_update_requested', [
            'packages' => $all ? 'all' : $packages,
            'package_manager' => $packageManager,
            'activity_id' => $activity->id,
        ]);

        return $activity;
    }
}
