<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Node\UpdateNodeWorkloadSettings;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\Sections\Concerns\UpdatesClusterWorkload;
use App\Models\NodeWorkload;
use App\Support\ClusterGitOptions;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;

/**
 * The Advanced page of a Git application on a cluster (cluster-application/partials/advanced.blade.php): the webhook
 * deployment settings and the Git options. components/resource/sections/ClusterAdvanced.svelte.
 */
class ClusterAdvancedSection extends Controller implements ResourceSection, SectionRoutes
{
    use UpdatesClusterWorkload;

    public static function routeNames(): array
    {
        return ['project.cluster-application.advanced'];
    }

    public static function component(): string
    {
        return 'ClusterAdvanced';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeWorkload $resource */
        return [
            'deployment' => [
                'isAutoDeployEnabled' => (bool) $resource->is_auto_deploy_enabled,
                'isAutoCancelQueuedDeploymentsEnabled' => (bool) $resource->is_auto_cancel_queued_deployments_enabled,
                'isAutoCancelBuildingDeploymentsEnabled' => (bool) $resource->is_auto_cancel_building_deployments_enabled,
            ],
            'gitOptions' => ClusterGitOptions::form($resource),
            'urls' => [
                'deployment' => self::url($request, 'advanced.deployment'),
                'gitOptions' => self::url($request, 'advanced.git-options'),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        Route::post('/advanced/deployment', [self::class, 'saveDeploymentSettings'])->name('project.cluster-application.advanced.deployment');
        Route::post('/advanced/git-options', [self::class, 'saveGitOptions'])->name('project.cluster-application.advanced.git-options');
    }

    /**
     * Livewire Show::saveDeploymentSettings().
     */
    public function saveDeploymentSettings(Request $request): JsonResponse
    {
        $workload = $this->workloadToUpdate($request);
        $input = $request->validate([
            'isAutoDeployEnabled' => ['required', 'boolean'],
            'isAutoCancelQueuedDeploymentsEnabled' => ['required', 'boolean'],
            'isAutoCancelBuildingDeploymentsEnabled' => ['required', 'boolean'],
        ]);

        return $this->saveSetting(function () use ($workload, $input): string {
            UpdateNodeWorkloadSettings::make()->deploymentSettings(
                $workload,
                (bool) $input['isAutoDeployEnabled'],
                (bool) $input['isAutoCancelQueuedDeploymentsEnabled'],
                (bool) $input['isAutoCancelBuildingDeploymentsEnabled'],
            );

            return 'Deployment settings updated.';
        });
    }

    /**
     * Livewire Show::saveGitOptions().
     */
    public function saveGitOptions(Request $request): JsonResponse
    {
        $workload = $this->workloadToUpdate($request);
        $options = ClusterGitOptions::fromRequest($request);

        return $this->saveSetting(function () use ($workload, $options): string {
            UpdateNodeWorkloadSettings::make()->gitOptions($workload, $options);

            return 'Git settings saved. The next build uses them.';
        });
    }
}
