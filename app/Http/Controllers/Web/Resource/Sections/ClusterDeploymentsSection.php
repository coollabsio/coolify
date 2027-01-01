<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Models\NodeWorkload;
use App\Support\ClusterDeploymentHistory;
use App\Support\ClusterDeploymentLog;
use Carbon\CarbonInterface;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;

/**
 * Deployment Logs, one deployment, and one build of a cluster application or cluster database
 * (cluster-application/partials/{deployments,deployment-history,deployment}.blade.php):
 * components/resource/sections/ClusterDeployments.svelte. The history and the log are one section, so a click on a row
 * opens its log without a visit. The search, the filters, the sort, and the page are in the query of the poll.
 */
class ClusterDeploymentsSection extends Controller implements ResourceSection, SectionRoutes
{
    use ToastsHandledErrors;

    /** The wire:poll of show.blade.php: while the shown deployment runs, and otherwise. */
    private const ACTIVE_POLL_MS = 2000;

    private const POLL_MS = 10000;

    public static function routeNames(): array
    {
        return ['project.cluster-application.deployments', 'project.cluster-application.deployment.show', 'project.cluster-application.build.show'];
    }

    public static function component(): string
    {
        return 'ClusterDeployments';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeWorkload $resource */
        $route = $request->route();
        $selected = match (true) {
            is_string($route->parameter('build_uuid')) => ClusterDeploymentLog::for($resource, 'build', $route->parameter('build_uuid')),
            is_string($route->parameter('deployment_uuid')) => ClusterDeploymentLog::for($resource, 'deployment', $route->parameter('deployment_uuid')),
            default => null,
        };
        $canDeploy = Gate::allows('deploy', $resource);
        $search = $request->query('search');
        $filters = $request->query('filters');
        $history = (new ClusterDeploymentHistory(
            $resource,
            search: is_string($search) ? $search : '',
            filters: is_array($filters) ? array_values(array_filter($filters, is_string(...))) : [],
            sort: $request->query('sort') === 'oldest' ? 'oldest' : 'newest',
            absoluteUrls: false,
        ))->page((int) filter_var($request->query('page'), FILTER_VALIDATE_INT));
        $parameters = ['project_uuid' => $route->parameter('project_uuid'), 'environment_uuid' => $route->parameter('environment_uuid'), 'workload_uuid' => $resource->uuid];

        return [
            'pollInterval' => $selected !== null && $selected['isActive'] ? self::ACTIVE_POLL_MS : self::POLL_MS,
            'history' => [...$history, 'rows' => array_map(fn (array $row): array => [
                ...$row,
                'createdAt' => (string) $row['createdAt'],
                'age' => $row['createdAt']->diffForHumans(syntax: CarbonInterface::DIFF_ABSOLUTE, short: true),
                'rollbackDeploymentUuid' => $canDeploy ? $row['rollbackDeploymentUuid'] ?? null : null,
            ], $history['rows'])],
            'filterOptions' => ClusterDeploymentHistory::filterOptions($resource),
            'selected' => $selected,
            'canDeploy' => $canDeploy,
            'urls' => [
                'rollback' => route('project.cluster-application.deployments.rollback', $parameters, absolute: false),
                'cancelBuild' => route('project.cluster-application.builds.cancel', $parameters, absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        Route::post('/deployments/rollback', [self::class, 'rollback'])->name("project.{$type}.deployments.rollback");
        Route::post('/builds/cancel', [self::class, 'cancelBuild'])->name("project.{$type}.builds.cancel");
    }

    /**
     * Livewire ClusterApplication\Show::rollback(), from a confirmation dialog.
     */
    public function rollback(Request $request): JsonResponse
    {
        $workload = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('deploy', $workload);
        $deploymentUuid = $request->validate(['deployment_uuid' => ['required', 'string', 'max:255']])['deployment_uuid'];

        try {
            ['toasts' => $toasts, 'redirect' => $redirect] = ClusterDeploymentHistory::rollback($workload, $deploymentUuid, $request->user());
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => $this->handledErrorMessage($e)]]);
        }

        return response()->json(array_filter([
            'toast' => $toasts === [] ? null : ['type' => $toasts[0][0], 'title' => 'Info', 'description' => $toasts[0][2]],
            'redirect' => $redirect === null ? null : route($redirect[0], $redirect[1], absolute: false),
        ]));
    }

    /**
     * Livewire ClusterApplication\Show::cancelBuild().
     */
    public function cancelBuild(Request $request): JsonResponse
    {
        $workload = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('deploy', $workload);
        $buildUuid = $request->validate(['build_uuid' => ['required', 'string', 'max:255']])['build_uuid'];

        try {
            ClusterDeploymentHistory::cancelBuild($workload, $buildUuid, $request->user());
        } catch (\Throwable $e) {
            return SectionResponse::error($this->handledErrorMessage($e));
        }

        return SectionResponse::success('Build cancelled.');
    }
}
