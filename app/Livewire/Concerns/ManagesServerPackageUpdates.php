<?php

namespace App\Livewire\Concerns;

use App\Actions\Server\Patching\PackageActionRefused;
use App\Actions\Server\Patching\ServerPatching;
use App\Actions\Server\Patching\StartRemoveUnusedPackages;
use App\Actions\Server\Patching\StartServerPackageUpdate;
use App\Actions\Server\Patching\StartServerReboot;

/**
 * Package updates and the reboot of a server, from the saved result of the last patch check.
 * The component must have a public `$server` and a `loadResult()` method, and authorize `update` before it calls these methods.
 */
trait ManagesServerPackageUpdates
{
    public function rebootServer()
    {
        try {
            $this->authorize('update', $this->server);
            try {
                StartServerReboot::run($this->server);
            } finally {
                $this->loadResult();
            }
            $this->dispatch('success', StartServerReboot::STARTED_MESSAGE);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Removes packages that nothing needs anymore and old kernels (apt autoremove or the equivalent).
     */
    public function removeUnusedPackages()
    {
        try {
            $this->authorize('update', $this->server);
            try {
                $activity = StartRemoveUnusedPackages::run($this->server);
            } catch (PackageActionRefused $e) {
                $this->dispatch('error', message: $e->getMessage());

                return;
            }
            $this->dispatch('startupdate');
            $this->dispatch('activityMonitor', $activity->id);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * @param  list<string>  $packages
     * @return bool True when the update started.
     */
    private function runUpdate(bool $all = false, array $packages = []): bool
    {
        try {
            $activity = StartServerPackageUpdate::run($this->server, $all, $packages);
        } catch (PackageActionRefused $e) {
            $this->dispatch('error', message: $e->getMessage());

            return false;
        }
        $this->dispatch('startupdate');
        $this->dispatch('activityMonitor', $activity->id);

        return true;
    }

    /**
     * @param  array<string, mixed>  $context
     */
    private function auditPatchAction(string $action, array $context, string $level = 'info'): void
    {
        ServerPatching::audit($this->server, $action, $context, $level);
    }

    /**
     * A transferred server is an archive: another instance manages the host.
     */
    private function ensureManagedHere(): void
    {
        ServerPatching::ensureManagedHere($this->server);
    }
}
