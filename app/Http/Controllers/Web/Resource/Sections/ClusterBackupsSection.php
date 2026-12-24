<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Node\ImportNodeDatabase;
use App\Actions\Node\ManageNodeDatabaseBackups;
use App\Actions\Node\ManageNodeVolumeBackups;
use App\Actions\Node\RestoreNodeDatabase;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\NodeWorkload;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Support\ClusterBackups;
use App\Support\ClusterDatabaseImport;
use Illuminate\Contracts\Pagination\LengthAwarePaginator;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use RuntimeException;
use Throwable;

/**
 * The Backups pages of a cluster application or database (cluster-application/partials/backups.blade.php with Livewire
 * Project\ClusterApplication\{DatabaseBackups,DatabaseImport,VolumeBackups}): components/resource/sections/ClusterBackups.svelte.
 * The list, and one schedule with its executions (?page=). The logic for both UIs is in ClusterBackups and ClusterDatabaseImport.
 *
 * It polls every 5 s while an import, a restore, or a shown execution runs, and ClusterBackups.svelte refreshes it on BackupCreated.
 * The relative times are the text of the server, as in Livewire: they change with a refresh, and the
 * components keep their form state then.
 */
class ClusterBackupsSection extends Controller implements ResourceSection, SectionRoutes
{
    private const array ACTIVE_STATES = ['queued', 'running'];

    public static function routeNames(): array
    {
        return ['project.cluster-application.backups', 'project.cluster-application.backup.show'];
    }

    public static function component(): string
    {
        return 'ClusterBackups';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeWorkload $resource */
        $backupUuid = $request->route('backup_uuid');
        $parameters = self::workloadParameters($request);
        // A database has dump backups (decision 0010) next to the volume backups of decision 0009.
        $databaseBackup = $backupUuid === null || ! $resource->isDatabase()
            ? null
            : ManageNodeDatabaseBackups::schedulesOf($resource)->where('uuid', $backupUuid)->first();
        $volumeBackup = $backupUuid === null || $databaseBackup !== null
            ? null
            : ManageNodeVolumeBackups::schedulesOf($resource)->with('backupable.node')->where('uuid', $backupUuid)->firstOrFail();
        $backup = $databaseBackup ?? $volumeBackup;

        $import = $resource->isDatabase() && $volumeBackup === null ? ImportNodeDatabase::state($resource) : [];
        $restore = $resource->isDatabase() && $volumeBackup === null ? RestoreNodeDatabase::state($resource) : [];
        $restoreActive = in_array($restore['state'] ?? null, self::ACTIVE_STATES, true);
        $executions = $backup?->executions()->with('s3Replicas.s3')
            ->paginate(ClusterBackups::PER_PAGE, ['*'], 'page', max(1, (int) $request->query('page', 1)));
        $polls = $restoreActive
            || in_array($import['state'] ?? null, self::ACTIVE_STATES, true)
            || $executions?->getCollection()->contains('status', 'running');

        return [
            'pollInterval' => $polls ? 5000 : null,
            'isDatabase' => $resource->isDatabase(),
            'canUpdate' => Gate::allows('update', $resource),
            'canDelete' => Gate::allows('delete', $resource),
            'callouts' => array_values(array_filter([self::importCallout($import), self::restoreCallout($restore)])),
            'databases' => $backup === null && $resource->isDatabase() ? self::databaseList($resource, $request, $parameters) : null,
            'volumes' => $backup === null ? self::volumeList($resource, $parameters) : null,
            'schedule' => $backup === null ? null : self::schedule($resource, $backup, $executions, $restoreActive, $parameters),
            'urls' => [
                'index' => route('project.cluster-application.backups', $parameters, absolute: false),
                's3Storages' => route('storage.index', absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        Route::post('/backups/database-schedules', [self::class, 'createDatabaseSchedule'])->name("project.{$type}.backups.create-database");
        Route::post('/backups/volume-schedules', [self::class, 'createVolumeSchedule'])->name("project.{$type}.backups.create-volume");
        Route::prefix('database-import')->name("project.{$type}.database-import.")->group(function (): void {
            Route::post('/uploaded', [self::class, 'uploadFinished'])->name('uploaded');
            Route::post('/discard', [self::class, 'discardUpload'])->name('discard');
            Route::post('/check-s3', [self::class, 'checkS3File'])->name('check-s3');
            Route::post('/check-server', [self::class, 'checkServerFile'])->name('check-server');
            Route::post('/start', [self::class, 'startImport'])->name('start');
        });
        Route::prefix('backups/{backup_uuid}')->name("project.{$type}.backup.")->group(function (): void {
            Route::post('/save', [self::class, 'save'])->name('save');
            Route::post('/toggle', [self::class, 'toggle'])->name('toggle');
            Route::post('/run', [self::class, 'backupNow'])->name('run');
            Route::post('/delete', [self::class, 'deleteSchedule'])->name('delete');
            Route::post('/executions/delete', [self::class, 'deleteExecution'])->name('executions.delete');
            Route::post('/executions/restore', [self::class, 'restore'])->name('executions.restore');
        });
    }

    /** Livewire DatabaseBackups::createSchedule(). */
    public function createDatabaseSchedule(Request $request): JsonResponse
    {
        $workload = $this->workload($request);
        $this->authorize('update', $workload);
        abort_unless($workload->isDatabase(), 404);
        $input = $request->validate([
            'newFrequency' => ['required', 'string'],
            'newS3StorageId' => ['required', 'integer'],
        ]);
        try {
            $backup = ClusterBackups::createDatabaseSchedule($workload, $input['newFrequency'], (int) $input['newS3StorageId'], $request->user());
        } catch (RuntimeException $exception) {
            return SectionResponse::error(e($exception->getMessage()));
        }

        return $this->openSchedule($request, 'Backup schedule created.', $backup);
    }

    /** Livewire VolumeBackups::createSchedule(). */
    public function createVolumeSchedule(Request $request): JsonResponse
    {
        $workload = $this->workload($request);
        $this->authorize('update', $workload);
        $input = $request->validate([
            'newVolumeUuid' => ['required', 'string'],
            'newFrequency' => ['required', 'string'],
            'newS3StorageId' => ['required', 'integer'],
        ]);
        try {
            $backup = ClusterBackups::createVolumeSchedule($workload, $input['newVolumeUuid'], $input['newFrequency'], (int) $input['newS3StorageId'], $request->user());
        } catch (RuntimeException $exception) {
            return SectionResponse::error(e($exception->getMessage()));
        }

        return $this->openSchedule($request, 'Storage backup schedule created.', $backup);
    }

    public function save(Request $request): JsonResponse
    {
        [$workload, $backup] = $this->backup($request);
        $this->authorize('update', $workload);
        if ($backup instanceof ScheduledDatabaseBackup) {
            ClusterBackups::saveDatabaseSchedule($workload, $backup, $request->validate(ClusterBackups::databaseRules(), ClusterBackups::DATABASE_MESSAGES), $request->user());

            return SectionResponse::success('Backup schedule saved.');
        }
        ClusterBackups::saveVolumeSchedule($workload, $backup, $request->validate(ClusterBackups::volumeRules()), $request->user());

        return SectionResponse::success('Storage backup schedule saved.');
    }

    public function toggle(Request $request): JsonResponse
    {
        [$workload, $backup] = $this->backup($request);
        $this->authorize('update', $workload);
        $backup->update(['enabled' => ! $backup->enabled]);

        return SectionResponse::success(($backup instanceof ScheduledDatabaseBackup ? 'Backups ' : 'Storage backups ').($backup->enabled ? 'enabled.' : 'disabled.'));
    }

    public function backupNow(Request $request): JsonResponse
    {
        [$workload, $backup] = $this->backup($request);
        $this->authorize('update', $workload);
        $isDump = $backup instanceof ScheduledDatabaseBackup;
        try {
            $isDump
                ? ManageNodeDatabaseBackups::make()->runNow($workload, $backup)
                : ManageNodeVolumeBackups::make()->runNow($workload, $backup);
        } catch (Throwable $exception) {
            return SectionResponse::error(e($exception->getMessage()));
        }

        return SectionResponse::success($isDump ? 'Backup queued.' : 'Storage backup queued.');
    }

    /** Livewire DatabaseBackups::restore(). */
    public function restore(Request $request): JsonResponse
    {
        [$workload, $backup] = $this->backup($request);
        $this->authorize('update', $workload);
        abort_unless($backup instanceof ScheduledDatabaseBackup, 404);
        $executionId = $request->validate(['executionId' => ['required', 'integer']])['executionId'];
        ensurePasswordConfirmation($request->input('password'));
        try {
            ClusterBackups::restore($workload, $backup, (int) $executionId, $request->user());
        } catch (ModelNotFoundException $exception) {
            throw $exception;
        } catch (Throwable $exception) {
            return $this->toast('error', $exception->getMessage());
        }

        return $this->toast('success', 'Restore queued.');
    }

    public function deleteExecution(Request $request): JsonResponse
    {
        [$workload, $backup] = $this->backup($request);
        $this->authorize('delete', $workload);
        $input = $request->validate([
            'executionId' => ['required', 'integer'],
            'selectedActions' => ['present', 'array'],
            'selectedActions.*' => ['string'],
        ]);
        ensurePasswordConfirmation($request->input('password'));
        try {
            ClusterBackups::deleteExecution($backup, (int) $input['executionId'], $input['selectedActions']);
        } catch (RuntimeException $exception) {
            return $this->toast('error', $exception->getMessage());
        }

        return $this->toast('success', 'Backup deleted.');
    }

    public function deleteSchedule(Request $request): JsonResponse
    {
        [$workload, $backup] = $this->backup($request);
        $this->authorize('delete', $workload);
        $input = $request->validate([
            'selectedActions' => ['present', 'array'],
            'selectedActions.*' => ['string'],
        ]);
        ensurePasswordConfirmation($request->input('password'));
        try {
            ClusterBackups::deleteSchedule($workload, $backup, $input['selectedActions']);
        } catch (RuntimeException $exception) {
            return $this->toast('error', $exception->getMessage());
        }

        return $this->toast('success', $backup instanceof ScheduledDatabaseBackup ? 'Backup schedule deleted.' : 'Storage backup schedule deleted.', [
            'redirect' => route('project.cluster-application.backups', self::workloadParameters($request), absolute: false),
        ]);
    }

    /** Livewire DatabaseImport::uploadFinished(). The chunks go to NodeDatabaseUploadController. */
    public function uploadFinished(Request $request): JsonResponse
    {
        return ImportNodeDatabase::stagedUpload($this->importDatabase($request)) === null
            ? SectionResponse::error('The uploaded file does not exist. Upload it again.')
            : SectionResponse::toasts([]);
    }

    public function discardUpload(Request $request): JsonResponse
    {
        ClusterDatabaseImport::discardUpload($this->importDatabase($request));

        return SectionResponse::toasts([]);
    }

    public function checkS3File(Request $request): JsonResponse
    {
        $workload = $this->importDatabase($request);
        $input = $request->validate(['s3StorageId' => ['nullable', 'integer'], 's3Path' => ['nullable', 'string']]);
        try {
            $size = ClusterDatabaseImport::s3FileSize($workload, (int) ($input['s3StorageId'] ?? 0), (string) ($input['s3Path'] ?? ''), $request->user());
        } catch (Throwable $exception) {
            return SectionResponse::error(e($exception->getMessage()));
        }

        return $this->fileFound('File found in the storage.', $size);
    }

    public function checkServerFile(Request $request): JsonResponse
    {
        $workload = $this->importDatabase($request);
        $path = (string) ($request->validate(['serverPath' => ['nullable', 'string']])['serverPath'] ?? '');
        try {
            [, $size] = ImportNodeDatabase::inspectHostFile($workload, $path, $request->user());
        } catch (Throwable $exception) {
            return SectionResponse::error(e($exception->getMessage()));
        }

        return $this->fileFound('File found on the server.', $size);
    }

    /** Livewire DatabaseImport::runImport(), restoreFromS3(), and restoreFromServer(). */
    public function startImport(Request $request): JsonResponse
    {
        $workload = $this->importDatabase($request);
        $input = $request->validate([
            'source' => ['required', 'in:upload,s3,server'],
            'dumpAll' => ['required', 'boolean'],
            's3StorageId' => ['nullable', 'integer'],
            's3Path' => ['nullable', 'string'],
            'serverPath' => ['nullable', 'string'],
        ]);
        ensurePasswordConfirmation($request->input('password'));
        $dumpAll = (bool) $input['dumpAll'];
        try {
            match ($input['source']) {
                'upload' => ClusterDatabaseImport::startUpload($workload, $dumpAll, $request->user()),
                's3' => ClusterDatabaseImport::start($workload, ['type' => 's3', 's3_storage_id' => (int) ($input['s3StorageId'] ?? 0), 'path' => (string) ($input['s3Path'] ?? ''), 'dump_all' => $dumpAll], $request->user()),
                'server' => ClusterDatabaseImport::start($workload, ['type' => 'server', 'path' => (string) ($input['serverPath'] ?? ''), 'dump_all' => $dumpAll], $request->user()),
            };
        } catch (Throwable $exception) {
            return $this->toast('error', $exception->getMessage());
        }

        return $this->toast('success', 'Import queued.');
    }

    /**
     * @param  array<string, mixed>  $import  ImportNodeDatabase::state()
     * @return array{type: string, title: string, text: string, error: ?string}|null
     */
    private static function importCallout(array $import): ?array
    {
        return self::callout($import, 'Import', $import['file'] ?? 'The file', 'sent to the server');
    }

    /**
     * @param  array<string, mixed>  $restore  RestoreNodeDatabase::state()
     * @return array{type: string, title: string, text: string, error: ?string}|null
     */
    private static function restoreCallout(array $restore): ?array
    {
        return self::callout($restore, 'Restore', 'Backup of '.($restore['database'] ?? 'the database'), 'downloaded');
    }

    /**
     * @param  array<string, mixed>  $state
     * @return array{type: string, title: string, text: string, error: ?string}|null
     */
    private static function callout(array $state, string $label, string $subject, string $transferred): ?array
    {
        if (($state['state'] ?? null) === null) {
            return null;
        }
        [$title, $type] = match ($state['state']) {
            'queued' => ["{$label} queued", 'info'],
            'running' => ["{$label} in progress", 'warning'],
            'succeeded' => ["{$label} finished", 'success'],
            default => ["{$label} failed", 'danger'],
        };
        $text = [$subject];
        if (in_array($state['state'], self::ACTIVE_STATES, true) && ($state['bytes_total'] ?? 0) > 0) {
            $text[] = '· '.formatBytes((int) ($state['bytes_done'] ?? 0)).' of '.formatBytes((int) $state['bytes_total']).' '.$transferred;
        }
        if (filled($state['updated_at'] ?? null)) {
            $text[] = '· '.Carbon::parse($state['updated_at'])->diffForHumans();
        }

        return ['type' => $type, 'title' => $title, 'text' => implode(' ', $text), 'error' => filled($state['error'] ?? null) ? (string) $state['error'] : null];
    }

    /**
     * @param  array<string, string>  $parameters
     * @return array<string, mixed>
     */
    private static function databaseList(NodeWorkload $workload, Request $request, array $parameters): array
    {
        $canUpdate = Gate::allows('update', $workload);
        $schedules = ClusterBackups::databaseSchedules($workload)->get();
        $hasDatabases = $workload->database_type?->backupDatabaseKey() !== null;
        $supportsDumps = $workload->database_type?->dumpEngine() !== null;

        return [
            'supportsDumps' => $supportsDumps,
            'enabled' => $schedules->where('enabled', true)->count(),
            'executions' => (int) $schedules->sum('executions_count'),
            'schedules' => $schedules->map(function (ScheduledDatabaseBackup $schedule) use ($hasDatabases, $parameters): array {
                [$statusLabel, $statusType] = match (data_get($schedule->latest_log, 'status')) {
                    'success' => ['Success', 'success'],
                    'running' => ['In progress', 'warning'],
                    'failed' => ['Failed', 'error'],
                    default => ['Never run', 'neutral'],
                };

                return [
                    'uuid' => $schedule->uuid,
                    'href' => route('project.cluster-application.backup.show', [...$parameters, 'backup_uuid' => $schedule->uuid], absolute: false),
                    'frequency' => $schedule->frequency,
                    'content' => $schedule->dump_all || ! $hasDatabases ? 'All databases' : ($schedule->databases_to_backup ?: 'Initial database'),
                    'enabled' => (bool) $schedule->enabled,
                    'statusLabel' => $statusLabel,
                    'statusType' => $statusType,
                    'lastRun' => $schedule->latest_log?->finished_at?->diffForHumans(),
                    's3' => $schedule->s3?->name,
                    'executions' => $schedule->executions_count,
                ];
            })->all(),
            'create' => $canUpdate && $supportsDumps ? [
                'url' => route('project.cluster-application.backups.create-database', $parameters, absolute: false),
                'volumes' => null,
                's3Options' => ClusterBackups::s3Options($workload),
                's3StorageId' => ClusterBackups::defaultStorageId($workload),
            ] : null,
            'import' => $canUpdate && ImportNodeDatabase::supports($workload) ? self::import($workload, $request, $parameters) : null,
        ];
    }

    /**
     * @param  array<string, string>  $parameters
     * @return array<string, mixed>
     */
    private static function import(NodeWorkload $workload, Request $request, array $parameters): array
    {
        $data = ClusterDatabaseImport::data($workload, $request->user());
        $upload = $data['upload'];
        $url = fn (string $name): string => route("project.cluster-application.database-import.{$name}", $parameters, absolute: false);

        return [
            ...$data,
            'upload' => $upload === null ? null : [
                'filename' => $upload['filename'],
                'summary' => formatBytes($upload['size']).' · '.($upload['format'] === 'sql' ? 'SQL' : 'Archive').($upload['compression'] !== 'none' ? ' · '.$upload['compression'] : ''),
            ],
            'urls' => [
                'upload' => route('upload.cluster-database', ['workloadUuid' => $workload->uuid], absolute: false),
                'uploaded' => $url('uploaded'),
                'discard' => $url('discard'),
                'checkS3' => $url('check-s3'),
                'checkServer' => $url('check-server'),
                'start' => $url('start'),
            ],
        ];
    }

    /**
     * @param  array<string, string>  $parameters
     * @return array<string, mixed>
     */
    private static function volumeList(NodeWorkload $workload, array $parameters): array
    {
        $volumes = ManageNodeVolumeBackups::volumesOf($workload);
        $schedules = ClusterBackups::volumeSchedules($workload)->get();
        $options = ClusterBackups::newVolumeOptions($volumes, $schedules);

        return [
            'enabled' => $schedules->where('enabled', true)->count(),
            'executions' => (int) $schedules->sum('executions_count'),
            // The row of components/volume-backups/ScheduleTable.svelte.
            'schedules' => $schedules->map(function (ScheduledVolumeBackup $schedule) use ($parameters): array {
                $latest = $schedule->latestExecution;
                [$statusLabel, $statusType] = match ($latest?->status) {
                    'running' => ['In progress', 'warning'],
                    'success' => ['Success', 'success'],
                    'failed' => ['Failed', 'error'],
                    default => [$schedule->enabled ? 'Waiting' : 'Disabled', 'neutral'],
                };

                return [
                    'key' => $schedule->uuid,
                    'uuid' => $schedule->uuid,
                    'kind' => 'storage',
                    'name' => $schedule->targetName(),
                    'type' => $schedule->targetType(),
                    'frequency' => $schedule->frequency,
                    'enabled' => (bool) $schedule->enabled,
                    'status' => strtolower($statusLabel),
                    'statusLabel' => $statusLabel,
                    'statusType' => $statusType,
                    'lastRunAt' => $latest?->finished_at?->timestamp ?? ($latest?->status === 'running' ? PHP_INT_MAX : 0),
                    'lastRun' => $latest?->finished_at?->diffForHumans() ?? ($latest?->status === 'running' ? 'Running now' : 'Never'),
                    'saveS3' => true,
                    's3Names' => $schedule->s3 === null ? [] : [$schedule->s3->name],
                    's3Tooltip' => 'S3 storage: '.($schedule->s3->name ?? 'Unavailable'),
                    'executions' => $schedule->executions_count,
                    'canBackup' => false,
                    'backupTitle' => null,
                    'href' => route('project.cluster-application.backup.show', [...$parameters, 'backup_uuid' => $schedule->uuid], absolute: false),
                ];
            })->all(),
            'addStorageUrl' => $volumes->isEmpty() ? route('project.cluster-application.storage', $parameters, absolute: false) : null,
            'create' => $options !== [] && Gate::allows('update', $workload) ? [
                'url' => route('project.cluster-application.backups.create-volume', $parameters, absolute: false),
                'volumes' => $options,
                's3Options' => ClusterBackups::s3Options($workload),
                's3StorageId' => ClusterBackups::defaultStorageId($workload),
            ] : null,
        ];
    }

    /**
     * @param  array<string, string>  $parameters
     * @return array<string, mixed>
     */
    private static function schedule(NodeWorkload $workload, ScheduledDatabaseBackup|ScheduledVolumeBackup $backup, LengthAwarePaginator $executions, bool $restoreActive, array $parameters): array
    {
        $isDump = $backup instanceof ScheduledDatabaseBackup;
        $url = fn (string $name): string => route("project.cluster-application.backup.{$name}", [...$parameters, 'backup_uuid' => $backup->uuid], absolute: false);

        return [
            'kind' => $isDump ? 'database' : 'volume',
            'uuid' => $backup->uuid,
            'title' => $isDump ? $backup->frequency : $backup->targetName(),
            // The typed confirmation of "Delete backup schedule".
            'deleteConfirmation' => $isDump ? $workload->name : $backup->targetName(),
            'databaseName' => $workload->name,
            'enabled' => (bool) $backup->enabled,
            'nodeSupportsBackups' => $isDump ? ClusterBackups::nodeSupportsDumps($workload) : ManageNodeVolumeBackups::supportsBackups($backup->backupable?->node),
            'hasDatabases' => $workload->database_type?->backupDatabaseKey() !== null,
            'target' => $isDump ? null : [
                'type' => $backup->targetType(),
                'summary' => $backup->targetName().' · '.$backup->backupable?->mount_path.' · '.($backup->backupable?->node->name ?? 'not created yet'),
            ],
            'form' => $isDump ? ClusterBackups::databaseForm($backup) : ClusterBackups::volumeForm($backup),
            'timezone' => ClusterBackups::timezone(),
            's3Options' => ClusterBackups::s3Options($workload, $backup->s3_storage_id),
            'executions' => [
                'total' => $executions->total(),
                'page' => $executions->currentPage(),
                'lastPage' => $executions->lastPage(),
                'from' => $executions->firstItem() ?? 0,
                'to' => $executions->lastItem() ?? 0,
                'rows' => $executions->getCollection()->map(fn (ScheduledDatabaseBackupExecution|ScheduledVolumeBackupExecution $execution): array => self::execution($execution, $isDump, $restoreActive))->all(),
            ],
            'urls' => [
                'save' => $url('save'),
                'toggle' => $url('toggle'),
                'run' => $url('run'),
                'delete' => $url('delete'),
                'deleteExecution' => $url('executions.delete'),
                'restore' => $isDump ? $url('executions.restore') : null,
            ],
        ];
    }

    /** @return array<string, mixed> */
    private static function execution(ScheduledDatabaseBackupExecution|ScheduledVolumeBackupExecution $execution, bool $isDump, bool $restoreActive): array
    {
        $running = $execution->status === 'running';
        $finishedAt = $execution->finished_at ?? $execution->updated_at;
        $live = $execution->status === 'success' && $execution->s3_uploaded === true && ! $execution->s3_storage_deleted;

        return [
            'id' => $execution->id,
            'running' => $running,
            'statusLabel' => $running ? 'In progress' : str($execution->status)->headline()->toString(),
            'statusType' => match ($execution->status) {
                'running' => 'warning',
                'success' => 'success',
                'failed' => 'error',
                default => 'neutral',
            },
            'database' => $isDump ? $execution->database_name ?? '-' : null,
            'filename' => $execution->filename,
            'sha256' => $execution->sha256,
            'runningFor' => $running ? calculateDuration($execution->created_at, now()) : null,
            'finishedAt' => $running ? null : $finishedAt->format('Y-m-d H:i:s'),
            'finishedAgo' => $running ? null : $finishedAt->diffForHumans().' · '.calculateDuration($execution->created_at, $finishedAt),
            'size' => $execution->size > 0 ? formatBytes($execution->size) : '-',
            'replicas' => $isDump ? [] : $execution->s3Replicas->map(fn ($replica): array => [
                'id' => $replica->id,
                'label' => $replica->s3->name ?? 'Removed S3 storage',
                'status' => $replica->s3_storage_deleted ? 'deleted' : match ($replica->s3_uploaded) {
                    true => null,
                    false => 'failed',
                    default => $running ? 'pending' : 'not uploaded',
                },
                'type' => $replica->s3_storage_deleted || $replica->s3_uploaded === null ? 'neutral' : ($replica->s3_uploaded ? 'success' : 'error'),
            ])->all(),
            'canRestore' => $isDump && $live && filled($execution->sha256) && ! $restoreActive,
            // The archive is in S3, so the delete dialog offers to delete it there too.
            'inS3' => $live,
            'confirmationText' => $execution->filename ?? $execution->uuid,
            'message' => $execution->message,
        ];
    }

    private function workload(Request $request): NodeWorkload
    {
        /** @var NodeWorkload */
        return ConfigurationResource::fromRequest($request)->resource;
    }

    /**
     * The schedule of the route, on the workload of the route.
     *
     * @return array{0: NodeWorkload, 1: ScheduledDatabaseBackup|ScheduledVolumeBackup}
     */
    private function backup(Request $request): array
    {
        $workload = $this->workload($request);
        $uuid = (string) $request->route('backup_uuid');
        $backup = $workload->isDatabase() ? ManageNodeDatabaseBackups::schedulesOf($workload)->where('uuid', $uuid)->first() : null;

        return [$workload, $backup ?? ManageNodeVolumeBackups::schedulesOf($workload)->with('backupable.node')->where('uuid', $uuid)->firstOrFail()];
    }

    /** The database of the import endpoints (Livewire DatabaseImport::mount() and the `update` check of its methods). */
    private function importDatabase(Request $request): NodeWorkload
    {
        $workload = $this->workload($request);
        $this->authorize('update', $workload);
        abort_unless(ImportNodeDatabase::supports($workload), 404);

        return $workload;
    }

    private function openSchedule(Request $request, string $message, ScheduledDatabaseBackup|ScheduledVolumeBackup $backup): JsonResponse
    {
        return SectionResponse::toasts([['success', 'Success', $message]], [
            'redirect' => route('project.cluster-application.backup.show', [...self::workloadParameters($request), 'backup_uuid' => $backup->uuid], absolute: false),
        ]);
    }

    /** @return array<string, string> */
    private static function workloadParameters(Request $request): array
    {
        return array_diff_key($request->route()->parameters(), ['backup_uuid' => null]);
    }

    private function fileFound(string $message, int $size): JsonResponse
    {
        return SectionResponse::toasts([['success', 'Success', $message.' Size: '.formatBytes($size)]], ['size' => formatBytes($size)]);
    }

    /**
     * The answer of a confirmation dialog (lib/confirmation.ts).
     *
     * @param  array<string, string>  $data
     */
    private function toast(string $type, string $message, array $data = []): JsonResponse
    {
        return response()->json([...$data, 'toast' => ['type' => $type, 'title' => ucfirst($type), 'description' => e($message)]]);
    }
}
