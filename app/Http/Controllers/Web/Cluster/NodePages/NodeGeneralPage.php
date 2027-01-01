<?php

namespace App\Http\Controllers\Web\Cluster\NodePages;

use App\Models\Node;
use App\Models\NodeBuild;
use App\Support\NodeGeneralData;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Route;

/**
 * The "General" page of a cluster server (the `general` section of Livewire\Node\Show).
 */
class NodeGeneralPage extends NodePage
{
    public static function routeName(): string
    {
        return 'node.show';
    }

    public static function component(): string
    {
        return 'Node/General';
    }

    public function props(Node $node, Request $request): array
    {
        return [
            'canUpdate' => $request->user()->can('update', $node),
            'canManageSentinel' => $request->user()->can('manageSentinel', $node),
            'timezones' => fn () => timezone_identifiers_list(),
            'form' => function () use ($node): array {
                $form = NodeGeneralData::formValues($node);
                $form['connection']['settings'] = Arr::only($form['connection']['settings'], ['connection_timeout', 'server_timezone', 'wildcard_domain']);

                return $form;
            },
            'overview' => fn () => [
                'isUsable' => (bool) $node->is_usable,
                'validationLogs' => ! $node->is_usable && filled($node->validation_logs) ? $node->validation_logs : null,
                'isCrashDetectionSlow' => data_get($node->metadata, 'runtime_events') === 'unavailable',
                'details' => NodeGeneralData::overview($node),
                'privateIp' => $node->wireguard_ip ?: null,
            ],
            'lastImageCleanup' => fn () => NodeGeneralData::lastImageCleanup($node),
            'builds' => fn () => [
                'supportsConcurrentBuilds' => $node->supportsCapability(NodeBuild::CONCURRENT_CAPABILITY) === true,
                'memoryLimit' => filled($limit = data_get($node->metadata, 'builder_memory_limit_bytes')) ? formatBytes((int) $limit) : null,
                'isReplacePending' => data_get($node->metadata, 'builder_replace_pending') === true,
                'hasManyBuildSlots' => NodeGeneralData::hasManyBuildSlots(),
            ],
            'gpu' => fn () => [
                'check' => data_get($node->metadata, 'gpu_cdi_check'),
                'devices' => array_values((array) data_get($node->metadata, 'gpu_cdi_devices', [])),
            ],
            'actionUrl' => route('node.general.actions', ['node_uuid' => $node->uuid, 'action' => '__action__'], absolute: false),
        ];
    }

    public static function routes(): void
    {
        Route::post('/actions/general/{action}', [self::class, 'action'])
            ->whereIn('action', ['connection', 'image-cleanup', 'cleanup-images', 'build-limits', 'gpu', 'validate', 'refresh'])
            ->name('node.general.actions');
    }

    /** The save and button methods of the General section of Livewire\Node\Show. */
    public function action(Request $request, string $node_uuid, string $action): JsonResponse
    {
        $actions = $this->actions($request, $this->findNode($request, $node_uuid));

        return $this->answer(fn (): array => match ($action) {
            'connection' => $actions->saveConnection($request->array('connection')),
            'image-cleanup' => $actions->saveImageCleanup($request->array('imageCleanup')),
            'cleanup-images' => $actions->cleanupImages(),
            'build-limits' => $actions->saveBuildLimits($request->array('buildLimits')),
            'gpu' => $actions->saveGpu($request->boolean('gpuEnabled')),
            'validate' => $actions->validateNode(),
            'refresh' => $actions->refreshInformation(),
        }, fieldErrors: $action === 'connection');
    }
}
