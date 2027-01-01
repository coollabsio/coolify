<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Node\UpdateNodeWorkloadProxyOptions;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\Sections\Concerns\UpdatesClusterWorkload;
use App\Models\NodeWorkload;
use App\Support\ClusterMaintenance;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;

/**
 * The Maintenance Mode page of a cluster application (cluster-application/partials/maintenance.blade.php):
 * components/resource/sections/ClusterMaintenance.svelte. The v4 resources have MaintenanceSection.
 */
class ClusterMaintenanceSection extends Controller implements ResourceSection, SectionRoutes
{
    use UpdatesClusterWorkload;

    private const FIELDS = ['maintenance_page' => 'maintenancePage'];

    public static function routeNames(): array
    {
        return ['project.cluster-application.maintenance'];
    }

    public static function component(): string
    {
        return 'ClusterMaintenance';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeWorkload $resource */
        $unsupportedServers = ClusterMaintenance::unsupportedServers($resource);

        return [
            'isMaintenanceEnabled' => (bool) $resource->is_maintenance_enabled,
            'blockedReason' => ClusterMaintenance::blockedReason($resource, $unsupportedServers),
            'unsupportedServers' => $unsupportedServers,
            'hasDomain' => $resource->hasIngressRoutes(),
            'form' => ['maintenancePage' => (string) $resource->maintenance_page],
            'maxKb' => NodeWorkload::MAINTENANCE_PAGE_MAX_BYTES / 1024,
            'urls' => [
                'toggle' => self::url($request, 'maintenance.toggle'),
                'save' => self::url($request, 'maintenance.save'),
                'reset' => self::url($request, 'maintenance.reset'),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        Route::post('/maintenance/toggle', [self::class, 'toggle'])->name('project.cluster-application.maintenance.toggle');
        Route::post('/maintenance', [self::class, 'savePage'])->name('project.cluster-application.maintenance.save');
        Route::post('/maintenance/reset', [self::class, 'reset'])->name('project.cluster-application.maintenance.reset');
    }

    /**
     * Livewire Show::toggleMaintenance().
     */
    public function toggle(Request $request): JsonResponse
    {
        $workload = $this->workloadToUpdate($request);

        return $this->update($workload, ['is_maintenance_enabled' => ! $workload->is_maintenance_enabled], $request,
            fn (NodeWorkload $saved): string => $saved->is_maintenance_enabled ? 'Maintenance mode enabled.' : 'Maintenance mode disabled.');
    }

    /**
     * Livewire Show::saveMaintenancePage().
     */
    public function savePage(Request $request): JsonResponse
    {
        return $this->update($this->workloadToUpdate($request), ['maintenance_page' => $request->input('maintenancePage')], $request,
            fn (): string => 'Maintenance page saved.');
    }

    /**
     * Livewire Show::resetMaintenancePage().
     */
    public function reset(Request $request): JsonResponse
    {
        return $this->update($this->workloadToUpdate($request), ['maintenance_page' => null], $request,
            fn (): string => 'Default maintenance page restored.');
    }

    /**
     * Livewire Show::saveMaintenance().
     *
     * @param  array{is_maintenance_enabled?: bool, maintenance_page?: mixed}  $input
     * @param  callable(NodeWorkload): string  $message
     */
    private function update(NodeWorkload $workload, array $input, Request $request, callable $message): JsonResponse
    {
        return $this->save(
            fn (): string => $message(UpdateNodeWorkloadProxyOptions::run($workload, $input, $request->user())),
            self::FIELDS,
            'isMaintenanceEnabled',
        );
    }
}
