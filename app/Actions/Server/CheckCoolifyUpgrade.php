<?php

namespace App\Actions\Server;

use App\Models\InstanceSettings;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Whether a newer Coolify version is available, for the upgrade button of the page shell. The Livewire button
 * (App\Livewire\Upgrade) and the `upgrade` shared prop of the Svelte shell (App\Http\Middleware\HandleInertiaRequests)
 * use this action. The caller authorizes the user (instance admin).
 */
class CheckCoolifyUpgrade
{
    use AsAction;

    /**
     * $fullButton: the large button of the Updates settings page, which also offers a custom image tag.
     *
     * @return array{currentVersion: string, latestVersion: string, devMode: bool, updateChannel: string, isUpgradeAvailable: bool}
     */
    public function handle(bool $fullButton = false): array
    {
        $currentVersion = (string) config('constants.coolify.version');
        $latestVersion = get_latest_version_of_coolify();
        $devMode = isDev();
        $settings = InstanceSettings::find(0);
        $updateChannel = (string) data_get($settings, 'update_channel', 'stable');

        $state = fn (bool $isUpgradeAvailable, string $latestVersion): array => [
            'currentVersion' => $currentVersion,
            'latestVersion' => $latestVersion,
            'devMode' => $devMode,
            'updateChannel' => $updateChannel,
            'isUpgradeAvailable' => $isUpgradeAvailable,
        ];

        if ($devMode) {
            return $state(true, $latestVersion);
        }

        if (data_get($settings, 'update_channel') === 'custom') {
            $latestVersion = (string) $settings->update_custom_tag;

            return $state($fullButton && $latestVersion !== '', $latestVersion);
        }

        $hasNewerVersion = version_compare($latestVersion, $currentVersion, '>');
        $newVersionAvailable = (bool) data_get($settings, 'new_version_available', false);

        if ($settings && $newVersionAvailable && ! $hasNewerVersion) {
            $settings->update(['new_version_available' => false]);
            $newVersionAvailable = false;
        }

        return $state($hasNewerVersion && $newVersionAvailable, $latestVersion);
    }
}
