<?php

namespace App\Livewire\Project\Shared;

use App\Actions\Shared\SaveResourceMaintenancePage;
use App\Actions\Shared\ToggleResourceMaintenance;
use App\Models\Application;
use App\Models\Service;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

/**
 * Maintenance mode of an application or service: the proxy shows a maintenance page with
 * status 503 instead of the resource, and the containers keep running.
 */
class Maintenance extends Component
{
    use AuthorizesRequests;

    public Application|Service $resource;

    public bool $isMaintenanceEnabled = false;

    public ?string $maintenancePage = null;

    public function mount(): void
    {
        $this->isMaintenanceEnabled = (bool) $this->resource->is_maintenance_enabled;
        $this->maintenancePage = $this->resource->maintenance_page;
    }

    /**
     * Servers that run the resource with a supported proxy (Traefik or Caddy, not Swarm).
     */
    public function getIsSupportedProperty(): bool
    {
        return ToggleResourceMaintenance::isSupported($this->resource);
    }

    /**
     * Turn maintenance mode on or off. The header button calls this after the user confirms.
     */
    public function toggleMaintenance(): void
    {
        try {
            $this->authorize('update', $this->resource);
            $this->isMaintenanceEnabled = ToggleResourceMaintenance::run($this->resource);
            $this->dispatch('success', $this->isMaintenanceEnabled ? 'Maintenance mode enabled.' : 'Maintenance mode disabled.');
        } catch (\Throwable $e) {
            $this->isMaintenanceEnabled = (bool) $this->resource->fresh()?->is_maintenance_enabled;
            handleError($e, $this);
        }
    }

    public function submit(): void
    {
        try {
            $this->authorize('update', $this->resource);
            $this->validate(SaveResourceMaintenancePage::validationRules());
            SaveResourceMaintenancePage::run($this->resource, $this->maintenancePage);
            $this->dispatch('success', 'Maintenance page saved.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function resetMaintenancePage(): void
    {
        try {
            $this->authorize('update', $this->resource);
            SaveResourceMaintenancePage::run($this->resource, null);
            $this->maintenancePage = null;
            $this->dispatch('success', 'Default maintenance page restored.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.project.shared.maintenance');
    }
}
