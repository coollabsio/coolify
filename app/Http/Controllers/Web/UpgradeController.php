<?php

namespace App\Http\Controllers\Web;

use App\Actions\Server\CheckCoolifyUpgrade;
use App\Actions\Server\LoadCoolifyUpgradeStatus;
use App\Actions\Server\StartCoolifyUpgrade;
use App\Http\Controllers\Controller;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Response;

/**
 * The upgrade button and dialog of the Svelte page shell (components/shell/Upgrade/UpgradeButton.svelte), the Svelte
 * version of App\Livewire\Upgrade. Only an instance admin on a self-hosted instance sees it, so only one may call it.
 */
class UpgradeController extends Controller
{
    /**
     * The progress of a running upgrade. The dialog polls it during an upgrade, like getUpgradeStatus() of the Livewire button.
     */
    public function status(): JsonResponse
    {
        $this->authorizeUpgrade();

        return response()->json(LoadCoolifyUpgradeStatus::run(CheckCoolifyUpgrade::run()['latestVersion']));
    }

    /**
     * Starts the upgrade after the response, like upgrade() of the Livewire button.
     */
    public function start(): Response
    {
        $this->authorizeUpgrade();

        StartCoolifyUpgrade::run(CheckCoolifyUpgrade::run()['latestVersion']);

        return response()->noContent();
    }

    private function authorizeUpgrade(): void
    {
        abort_unless(isInstanceAdmin() && ! isCloud(), 403);
    }
}
