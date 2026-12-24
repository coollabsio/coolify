<?php

namespace App\Actions\Settings;

use App\Actions\Sentinel\FluxRuntime;
use App\Actions\Sentinel\RestartFlux;
use App\Models\InstanceSettings;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Turns Nodes on or off for the instance. Off hides the cluster pages and blocks new cluster work. Existing Nodes stay
 * connected (see nodesInUse()), so their workloads keep running. Livewire\Settings\Advanced and its Svelte version
 * (Web\Settings\AdvancedController) use it. The caller authorizes.
 */
class SetNodesEnabled
{
    use AsAction;

    public function handle(InstanceSettings $settings, bool $enabled): void
    {
        $settings->is_nodes_enabled = $enabled;
        UpdateAdvancedSettings::saveAndAudit($settings);
        if (FluxRuntime::shouldRun()) {
            rescue(fn () => RestartFlux::run(restart: false));
        }
    }
}
