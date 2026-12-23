<?php

namespace App\Actions\Shared;

use App\Models\Application;
use App\Models\Service;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Shared\Maintenance::submit() / resetMaintenancePage() and their Svelte endpoints
 * (Sections\MaintenanceSection): saves the custom maintenance page (null = the Coolify default page) and writes it
 * to the proxy while maintenance mode is on. The caller authorizes `update` and validates the page with validationRules().
 */
class SaveResourceMaintenancePage
{
    use AsAction;

    /**
     * @return array<string, list<mixed>>
     */
    public static function validationRules(): array
    {
        return [
            'maintenancePage' => ['nullable', 'string', proxyPageSizeRule('maintenance page')],
        ];
    }

    public function handle(Application|Service $resource, ?string $page): void
    {
        $resource->maintenance_page = filled($page) ? $page : null;
        $resource->save();
        if ($resource->is_maintenance_enabled) {
            $resource->syncMaintenancePage();
        }
    }
}
