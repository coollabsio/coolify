<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Docker\ReadContainerLogs;
use App\Actions\Node\ReadClusterContainerLogs;
use App\Actions\Node\ScaleNodeWorkload;
use App\Actions\Sentinel\FetchContainerLogs;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Models\Node;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Support\ClusterStackData;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use RuntimeException;

/**
 * Runtime Logs of a cluster application, cluster database, or cluster stack
 * (cluster-application/partials/logs.blade.php and cluster-stack/partials/logs.blade.php, with one Livewire
 * Project\Shared\GetLogs for each replica): components/resource/sections/ClusterLogs.svelte.
 *
 * The reads are JSON endpoints outside the project prefix (readRoutes()), so a stream does not switch the session team.
 * Each read names the workload, the Node, and the instance; it needs `update` on the workload.
 */
class ClusterLogsSection extends Controller implements ResourceSection
{
    public static function routeNames(): array
    {
        return ['project.cluster-application.logs', 'project.cluster-stack.logs'];
    }

    public static function component(): string
    {
        return 'ClusterLogs';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeWorkload|NodeStack $resource */
        $isStack = $resource instanceof NodeStack;
        $workloads = $isStack ? ClusterStackData::workloads($resource) : collect([$resource]);
        $parameters = ['type' => $isStack ? 'cluster-stack' : 'cluster-application', 'uuid' => $resource->uuid];
        $blocks = $workloads->flatMap(fn (NodeWorkload $workload): Collection => collect(ScaleNodeWorkload::labelledPlacements($workload->nodes))
            ->map(fn (array $placement): array => self::block($workload, $placement, $isStack ? $workload->stack_service : $workload->name)))
            ->values();
        // More replicas than services: each block names its server.
        $showsPlacement = $isStack && $blocks->count() > $workloads->count();

        return [
            'isStack' => $isStack,
            'blocks' => $blocks
                ->map(fn (array $block): array => $showsPlacement ? [...$block, 'title' => "{$block['title']} ({$block['label']})"] : $block)
                ->all(),
            'maxLines' => FetchContainerLogs::MAX_LINES,
            'urls' => [
                'logs' => route('resource.cluster-logs.read', $parameters, absolute: false),
                'copy' => route('resource.cluster-logs.copy', $parameters, absolute: false),
                'download' => route('resource.cluster-logs.download', $parameters, absolute: false),
            ],
        ];
    }

    /**
     * @param  array{node: Node, instance: int, label: string}  $placement
     * @return array<string, mixed>
     */
    private static function block(NodeWorkload $workload, array $placement, ?string $title): array
    {
        $node = $placement['node'];

        return [
            'workload' => $workload->uuid,
            'node' => $node->uuid,
            'instance' => $placement['instance'],
            'label' => $placement['label'],
            'title' => (string) $title,
            'container' => $workload->containerNameOn($node, $placement['instance']),
            'timezone' => getServerTimezone($node),
            'canRead' => $node->team_id === $workload->team_id && Gate::allows('update', $workload),
            'canExportRaw' => ReadContainerLogs::canExportRaw(auth()->user(), $workload),
        ];
    }

    public static function readRoutes(): void
    {
        Route::prefix('resources/cluster-logs/{type}/{uuid}')->whereIn('type', ['cluster-application', 'cluster-stack'])->name('resource.cluster-logs.')->middleware('nodes.enabled')->controller(self::class)->group(function () {
            Route::post('/read', 'read')->name('read');
            Route::post('/copy', 'copy')->name('copy');
            Route::post('/download', 'download')->name('download');
        });
    }

    /**
     * GetLogs::getLogs($since) and GetLogs::showAllLogs() (lines = -1). `unavailable` is the reason of a failed read.
     */
    public function read(Request $request, string $type, string $uuid): JsonResponse
    {
        [$workload, $node, $instance] = $this->placement($request, $type, $uuid);
        $lines = $this->tail($request);
        $since = $request->input('since');

        try {
            $logs = ReadClusterContainerLogs::read($node, $workload, $lines, is_string($since) ? $since : null, $instance);
        } catch (RuntimeException $exception) {
            return response()->json(['logs' => '', 'lines' => $lines, 'unavailable' => $exception->getMessage()]);
        }

        return response()->json(['logs' => $logs, 'lines' => $lines, 'unavailable' => null]);
    }

    /**
     * GetLogs::copyLogs(): the shown line count, always redacted.
     */
    public function copy(Request $request, string $type, string $uuid): JsonResponse
    {
        return $this->export($request, $type, $uuid, $this->tail($request), ReadContainerLogs::MAX_DISPLAY_SIZE_BYTES);
    }

    /**
     * GetLogs::downloadAllLogs(): as many lines as Sentinel sends, always redacted.
     */
    public function download(Request $request, string $type, string $uuid): JsonResponse
    {
        return $this->export($request, $type, $uuid, FetchContainerLogs::MAX_LINES, ReadContainerLogs::MAX_DOWNLOAD_SIZE_BYTES);
    }

    private function export(Request $request, string $type, string $uuid, int $lines, int $maxBytes): JsonResponse
    {
        [$workload, $node, $instance] = $this->placement($request, $type, $uuid);

        try {
            return response()->json(['logs' => ReadClusterContainerLogs::export($node, $workload, $lines, $maxBytes, $request->boolean('timestamps', true), $instance)]);
        } catch (RuntimeException $exception) {
            return response()->json(['message' => e($exception->getMessage())], 422);
        }
    }

    /**
     * The replica of the request: a workload of this resource, and one of its Nodes. GetLogs::canReadClusterLogs().
     *
     * @return array{0: NodeWorkload, 1: Node, 2: int}
     */
    private function placement(Request $request, string $type, string $uuid): array
    {
        $resource = ConfigurationResource::fromUuid($type, $uuid, $request->user())->resource;
        $this->authorize('view', $resource);
        $input = $request->validate([
            'workload' => ['required', 'string', 'max:255'],
            'node' => ['required', 'string', 'max:255'],
            'instance' => ['required', 'integer', 'min:1'],
        ]);
        $workload = $resource instanceof NodeStack
            ? $resource->workloads()->where('uuid', $input['workload'])->firstOrFail()
            : $resource;
        abort_unless($workload->uuid === $input['workload'], 404);
        $this->authorize('update', $workload);
        $node = $workload->nodes()->where('nodes.uuid', $input['node'])->wherePivot('instance', (int) $input['instance'])->firstOrFail();
        abort_unless(ReadClusterContainerLogs::canRead($request->user(), $workload, $node), 403);

        return [$workload, $node, (int) $input['instance']];
    }

    private function tail(Request $request): int
    {
        $lines = filter_var($request->input('lines'), FILTER_VALIDATE_INT);

        return ReadClusterContainerLogs::tail($lines === false ? null : $lines);
    }
}
