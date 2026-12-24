<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Node\FailOverNode;
use App\Actions\Node\NotifyNodeReachability;
use App\Actions\Node\ScaleNodeWorkload;
use App\Actions\Node\UpdateNodeWorkloadProxyOptions;
use App\Actions\Node\UpdateNodeWorkloadSettings;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\Sections\Concerns\UpdatesClusterWorkload;
use App\Models\Application;
use App\Models\Node;
use App\Models\NodeWorkload;
use App\Support\ClusterScaling;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;

/**
 * The Scaling page of a cluster application (cluster-application/partials/servers.blade.php): the servers that run it,
 * its replicas, the load balancer, and the failover. components/resource/sections/ClusterScaling.svelte.
 */
class ClusterScalingSection extends Controller implements ResourceSection, SectionRoutes
{
    use UpdatesClusterWorkload;

    public static function routeNames(): array
    {
        return ['project.cluster-application.servers'];
    }

    public static function component(): string
    {
        return 'ClusterScaling';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeWorkload $resource */
        ['servers' => $servers, 'serverReplicas' => $serverReplicas, 'placements' => $placements] = ClusterScaling::placements($resource);
        $cluster = $resource->nodes->first()?->cluster;
        $deployingReplicas = ClusterScaling::deployingReplicas($resource);
        $replicas = (int) $resource->replicas;

        return [
            'cluster' => $cluster === null ? null : ['name' => $cluster->name, 'href' => route('node-cluster.show', ['cluster_uuid' => $cluster->uuid], absolute: false)],
            'servers' => $servers->map(fn (Node $node): array => [
                'uuid' => $node->uuid,
                'name' => $node->name,
                'href' => route('node.show', ['node_uuid' => $node->uuid], absolute: false),
                'replicas' => $serverReplicas[$node->uuid] ?? 1,
                'offline' => NotifyNodeReachability::isOffline($node),
            ])->all(),
            'placements' => count($placements),
            'replicas' => $resource->isPreview() ? null : [
                'saved' => $replicas,
                'max' => ScaleNodeWorkload::MAX_REPLICAS,
                'deploying' => $deployingReplicas,
                'blockedReason' => $replicas > 1 ? null : $resource->replicasBlockedReason(),
                'isStackService' => $resource->node_stack_id !== null,
                'serverOptions' => ClusterScaling::serverOptions($resource),
                'form' => [
                    'replicas' => max(1, $replicas),
                    'selectedServerUuids' => $resource->selectedNodes()->pluck('nodes.uuid')->all(),
                ],
                'url' => self::url($request, 'servers.replicas'),
            ],
            'loadBalancer' => $resource->isPreview() ? null : [
                'unsupportedServers' => ClusterScaling::serversWithoutStickySessions($resource),
                'minMaxAge' => Application::MIN_STICKY_SESSION_MAX_AGE,
                'maxMaxAge' => Application::MAX_STICKY_SESSION_MAX_AGE,
                'form' => [
                    'isStickySessionEnabled' => (bool) $resource->is_sticky_session_enabled,
                    'stickySessionCookieName' => (string) $resource->sticky_session_cookie_name,
                    'stickySessionMaxAge' => (string) $resource->sticky_session_max_age,
                ],
                'url' => self::url($request, 'servers.load-balancer'),
            ],
            'failover' => ! FailOverNode::ENABLED || $resource->isPreview() ? null : [
                'isStackService' => $resource->node_stack_id !== null,
                'enabled' => $resource->is_failover_enabled !== false,
                'hasVolumeData' => $resource->hasVolumesWithData(),
                'url' => self::url($request, 'servers.failover'),
            ],
            // Extra replicas drain after the new ones run: poll until the count matches.
            'pollInterval' => count($placements) > $replicas || $deployingReplicas > 0 ? ClusterScaling::POLL_INTERVAL_MS : null,
        ];
    }

    public static function routes(string $type): void
    {
        Route::post('/servers/replicas', [self::class, 'saveReplicas'])->name('project.cluster-application.servers.replicas');
        Route::post('/servers/load-balancer', [self::class, 'saveLoadBalancer'])->name('project.cluster-application.servers.load-balancer');
        Route::post('/servers/failover', [self::class, 'saveFailover'])->name('project.cluster-application.servers.failover');
    }

    /**
     * Livewire Show::saveReplicas().
     */
    public function saveReplicas(Request $request): JsonResponse
    {
        $workload = $this->workloadToUpdate($request);
        $this->authorize('deploy', $workload);
        $input = $request->validate([
            'replicas' => ['required', 'integer', 'min:1', 'max:'.ScaleNodeWorkload::MAX_REPLICAS],
            'selectedServerUuids' => ['present', 'array'],
            'selectedServerUuids.*' => ['string'],
        ]);

        return $this->save(function () use ($workload, $input, $request): string {
            ScaleNodeWorkload::run($workload, (int) $input['replicas'], $request->user(), array_values($input['selectedServerUuids']));

            return 'Replicas saved.';
        }, ['selected_server_uuids' => 'selectedServerUuids']);
    }

    /**
     * Livewire Show::saveLoadBalancer().
     */
    public function saveLoadBalancer(Request $request): JsonResponse
    {
        $workload = $this->workloadToUpdate($request);
        $input = $request->validate([
            'isStickySessionEnabled' => ['required', 'boolean'],
            'stickySessionCookieName' => ['nullable', 'string'],
            'stickySessionMaxAge' => ['nullable', 'string'],
        ]);

        return $this->save(function () use ($workload, $input, $request): string {
            UpdateNodeWorkloadProxyOptions::run($workload, [
                'is_sticky_session_enabled' => $input['isStickySessionEnabled'],
                'sticky_session_cookie_name' => (string) ($input['stickySessionCookieName'] ?? ''),
                'sticky_session_max_age' => trim((string) ($input['stickySessionMaxAge'] ?? '')),
            ], $request->user());

            return 'Load balancer saved. Ingress servers apply it without a redeploy.';
        }, [
            'is_sticky_session_enabled' => 'isStickySessionEnabled',
            'sticky_session_cookie_name' => 'stickySessionCookieName',
            'sticky_session_max_age' => 'stickySessionMaxAge',
        ], 'stickySessionCookieName');
    }

    /**
     * Livewire Show::saveFailover().
     */
    public function saveFailover(Request $request): JsonResponse
    {
        abort_unless(FailOverNode::ENABLED, 404);
        $workload = $this->workloadToUpdate($request);
        $input = $request->validate(['enabled' => ['required', 'boolean']]);

        return $this->saveSetting(function () use ($workload, $input): string {
            UpdateNodeWorkloadSettings::make()->failover($workload, (bool) $input['enabled']);

            return 'Failover setting saved.';
        });
    }
}
