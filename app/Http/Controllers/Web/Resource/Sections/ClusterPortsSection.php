<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Node\PublishNodeWorkloadPort;
use App\Actions\Node\RemoveNodePublishedPort;
use App\Actions\Node\UpdateNodeWorkloadSettings;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\Sections\Concerns\UpdatesClusterWorkload;
use App\Models\NodeWorkload;
use App\Support\ClusterPublishedPorts;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;

/**
 * The Published Ports page of a cluster application or cluster database
 * (cluster-application/partials/ports.blade.php): components/resource/sections/ClusterPorts.svelte.
 */
class ClusterPortsSection extends Controller implements ResourceSection, SectionRoutes
{
    use UpdatesClusterWorkload;

    public static function routeNames(): array
    {
        return ['project.cluster-application.ports'];
    }

    public static function component(): string
    {
        return 'ClusterPorts';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeWorkload $resource */
        [
            'publishedPorts' => $ports,
            'publishedPortServers' => $servers,
            'publishedPortsSupported' => $supported,
            'outboundBlockingSupported' => $outboundBlockingSupported,
        ] = ClusterPublishedPorts::for($resource);

        return [
            'label' => $resource->kindLabel(),
            'supported' => $supported,
            'ports' => $ports,
            'servers' => $ports === [] ? [] : $servers,
            'outbound' => $resource->isPreview() ? null : [
                'enabled' => $resource->is_outbound_enabled !== false,
                'blockingSupported' => $outboundBlockingSupported,
            ],
            'urls' => [
                'publish' => self::url($request, 'ports.publish'),
                'remove' => self::url($request, 'ports.remove'),
                'outbound' => self::url($request, 'ports.outbound'),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        Route::post('/ports', [self::class, 'publish'])->name('project.cluster-application.ports.publish');
        Route::post('/ports/remove', [self::class, 'remove'])->name('project.cluster-application.ports.remove');
        Route::post('/ports/outbound', [self::class, 'saveOutbound'])->name('project.cluster-application.ports.outbound');
    }

    /**
     * Livewire Show::publishPort().
     */
    public function publish(Request $request): JsonResponse
    {
        $workload = $this->workloadToUpdate($request);
        $input = $request->validate([
            'newPortProtocol' => ['nullable', 'string'],
            'newPortContainerPort' => ['nullable', 'string'],
            'newPortHostPort' => ['nullable', 'string'],
            'newPortSources' => ['nullable', 'string'],
        ]);

        return $this->save(function () use ($workload, $input, $request): string {
            $port = PublishNodeWorkloadPort::run($workload, [
                'protocol' => $input['newPortProtocol'] ?? '',
                'container_port' => $input['newPortContainerPort'] ?? '',
                'host_port' => $input['newPortHostPort'] ?? '',
                'source_cidrs' => $input['newPortSources'] ?? '',
            ], $request->user());

            return 'Port '.PublishNodeWorkloadPort::label($port->spec()).' published. The servers of the cluster open it without a redeploy.';
        }, [
            'protocol' => 'newPortProtocol',
            'container_port' => 'newPortContainerPort',
            'host_port' => 'newPortHostPort',
            'source_cidrs' => 'newPortSources',
        ], 'newPortHostPort');
    }

    /**
     * Livewire Show::removePublishedPort().
     */
    public function remove(Request $request): JsonResponse
    {
        $workload = $this->workloadToUpdate($request);
        $input = $request->validate(['uuid' => ['required', 'string']]);
        $port = $workload->publishedPorts()->where('uuid', $input['uuid'])->firstOrFail();

        return $this->saveSetting(function () use ($port, $request): string {
            RemoveNodePublishedPort::run($port, $request->user());

            return 'Port removed. The servers of the cluster close it without a redeploy.';
        });
    }

    /**
     * Livewire Show::saveOutbound().
     */
    public function saveOutbound(Request $request): JsonResponse
    {
        $workload = $this->workloadToUpdate($request);
        $input = $request->validate(['enabled' => ['required', 'boolean']]);

        return $this->saveSetting(function () use ($workload, $input, $request): string {
            UpdateNodeWorkloadSettings::make()->outbound($workload, (bool) $input['enabled'], $request->user());

            return 'Outbound traffic setting saved. The cluster firewall applies it in a few seconds.';
        });
    }
}
