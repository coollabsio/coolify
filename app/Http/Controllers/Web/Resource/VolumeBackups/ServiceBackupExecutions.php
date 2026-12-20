<?php

namespace App\Http\Controllers\Web\Resource\VolumeBackups;

use App\Actions\VolumeBackup\ListServiceBackupExecutions;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Models\Application;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\Service;
use App\Services\FileDownloadStorageService;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;

/**
 * The executions list of the Svelte service and application backups pages (Livewire Project\Service\BackupExecutions):
 * one page of the runs of every database and storage schedule of the service or Docker Compose application, sorted on
 * the server, and the download of a run. The list polls index() (first page) and reloads it on BackupCreated, so the
 * routes are not under project/{project_uuid} (VolumeBackupController::readRoutes()). index() authorizes `view` on the
 * resource, download() `manageBackups`, like the Livewire methods.
 */
class ServiceBackupExecutions extends Controller
{
    public function index(Request $request, string $type, string $uuid): JsonResponse
    {
        $resource = $this->resource($request, $type, $uuid, 'view');

        return response()->json(self::page(
            $resource,
            $request->integer('page', 1),
            $request->integer('perPage', 10),
            (string) $request->query('sort', 'started_desc'),
        ));
    }

    /**
     * Livewire downloadExecution(): the URL to open now, or the id of a download that the instance download S3
     * storage prepares.
     */
    public function download(Request $request, string $type, string $uuid): JsonResponse
    {
        $resource = $this->resource($request, $type, $uuid, 'manageBackups');
        $request->validate(['uuid' => ['required', 'string']]);
        $row = ListServiceBackupExecutions::run($resource, 'started_desc', $request->string('uuid')->toString())->first();
        abort_unless($row, 404);

        if ($row->type === 'database') {
            $execution = ScheduledDatabaseBackupExecution::query()->with('scheduledDatabaseBackup')->findOrFail($row->id);
            $server = $execution->scheduledDatabaseBackup->server();
            $streamUrl = route('download.backup', $execution->id);
        } else {
            $execution = ScheduledVolumeBackupExecution::query()->with('scheduledVolumeBackup')->findOrFail($row->id);
            $server = $execution->scheduledVolumeBackup->server();
            $streamUrl = route('download.volume-backup', $execution->id);
        }

        return VolumeBackupController::prepareDownload($execution->local_storage_deleted ? null : $server, $execution->filename, $streamUrl);
    }

    /**
     * One page of the list, with the texts of the Blade view (livewire/project/service/backup-executions.blade.php).
     *
     * @return array{total: int, page: int, lastPage: int, perPage: int, from: int, to: int, sort: string, s3Downloads: bool, executions: list<array<string, mixed>>}
     */
    public static function page(Service|Application $resource, int $page, int $perPage, string $sort): array
    {
        $perPage = max(1, min(100, $perPage));
        $sort = ListServiceBackupExecutions::validSort($sort) ? $sort : 'started_desc';
        $paginator = ListServiceBackupExecutions::run($resource, $sort)->paginate($perPage, page: max(1, $page));
        if ($paginator->currentPage() > $paginator->lastPage()) {
            $paginator = ListServiceBackupExecutions::run($resource, $sort)->paginate($perPage, page: $paginator->lastPage());
        }
        $rows = ListServiceBackupExecutions::format($resource, collect($paginator->items()), Gate::allows('viewSensitive', $resource));
        $server = $resource->destination?->server;

        return [
            'total' => $paginator->total(),
            'page' => $paginator->currentPage(),
            'lastPage' => $paginator->lastPage(),
            'perPage' => $perPage,
            'from' => $paginator->firstItem() ?? 0,
            'to' => $paginator->lastItem() ?? 0,
            'sort' => $sort,
            's3Downloads' => FileDownloadStorageService::configuredStorage() !== null,
            'executions' => $rows->map(function (array $row) use ($server): array {
                $running = $row['status'] === 'running';
                $started = formatDateInServerTimezone($row['started_at'], $server);
                $finished = formatDateInServerTimezone($row['finished_at'], $server);

                return [
                    'id' => $row['id'],
                    'uuid' => $row['uuid'],
                    'target' => $row['target'],
                    'type' => $row['type'],
                    'schedule' => $row['schedule'],
                    's3Tooltip' => $row['s3_tooltip'],
                    'status' => $row['status'],
                    'statusLabel' => str($row['status'])->headline()->toString(),
                    'statusType' => match ($row['status']) {
                        'success' => 'success',
                        'failed' => 'error',
                        'running' => 'warning',
                        default => 'neutral',
                    },
                    'title' => 'Started: '.$started.($running ? '' : "\nEnded: ".$finished),
                    'started' => $started,
                    'startedAgo' => $row['started_at']->diffForHumans(),
                    'runningFor' => $running ? calculateDuration($row['started_at'], now()) : null,
                    'finishedAt' => $finished,
                    'finishedAgo' => $row['finished_at']->diffForHumans(),
                    'duration' => calculateDuration($row['started_at'], $row['finished_at']),
                    'size' => $row['size'] ? formatBytes($row['size']) : '-',
                    'filename' => $row['filename'],
                    'message' => $row['message'],
                    'downloadUrl' => $row['download_url'],
                ];
            })->values()->all(),
        ];
    }

    private function resource(Request $request, string $type, string $uuid, string $ability): Service|Application
    {
        $resource = ConfigurationResource::fromUuid($type, $uuid, $request->user())->resource;
        $this->authorize($ability, $resource);

        return $resource;
    }
}
