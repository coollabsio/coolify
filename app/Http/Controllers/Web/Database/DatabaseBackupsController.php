<?php

namespace App\Http\Controllers\Web\Database;

use App\Actions\Database\CleanupDatabaseExecutionHistory;
use App\Actions\Database\CreateDatabaseBackupSchedule;
use App\Actions\Database\DeleteDatabaseBackupExecution;
use App\Actions\Database\DeleteScheduledDatabaseBackup;
use App\Actions\Database\QueueDatabaseBackup;
use App\Actions\Database\SaveDatabaseBackupSchedule;
use App\Actions\Database\ToggleDatabaseBackupSchedule;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\ResourceLayout;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Http\Controllers\Web\Resource\VolumeBackups\VolumeBackupController;
use App\Jobs\PrepareFileDownloadJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\Project;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ServiceDatabase;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneInfluxdb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneSqlite;
use App\Services\FileDownloadStorageService;
use App\Support\DatabaseBackupScheduleForm;
use Carbon\Carbon;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the backups page of a standalone database (Livewire Project\Database\Backup\Index)
 * with the components it embeds: ScheduledBackups (the schedules, "Back up now", the database type of a migrated
 * database), CreateScheduledBackup, the schedule dialog (BackupEdit with its general and danger sections, and
 * BackupNowButton), ExecutionHistory (the executions of every schedule), and Import (components/database-import,
 * DatabaseImportController).
 *
 * The endpoints are under resources/backups/database/{uuid}, not under the project route: SwitchToResourceTeam must
 * not switch the session team on the polls, and like a mounted Livewire component they keep working on the database
 * after a team switch in another tab (ConfigurationResource::fromUuid(): the database in a team of the user). Each
 * endpoint authorizes the ability of the Livewire method it replaces on that database. The endpoints of the schedule
 * form (BackupSchedule.svelte) answer with the page props `backup` and `errors` like Web\Settings\BackupController;
 * the others answer JSON.
 *
 * The endpoints also serve the databases of a service (ServiceDatabase: Livewire BackupEdit and
 * CreateScheduledBackup in the backups page of the service, pages/Resource/ServiceBackups.svelte). The policies of a
 * service database are those of its service (ServiceDatabasePolicy), and the form endpoints answer with the backups
 * page of the service (VolumeBackupController::renderServiceIndex()).
 */
class DatabaseBackupsController extends Controller
{
    private const SORT_COLUMNS = ['schedule', 'status', 'started', 'size'];

    private const SORTS = ['schedule_asc', 'schedule_desc', 'status_asc', 'status_desc', 'started_asc', 'started_desc', 'size_asc', 'size_desc'];

    /**
     * Routes outside the project route group (see the class comment).
     */
    public static function routes(): void
    {
        Route::prefix('resources/backups/database/{uuid}')->name('database.backups.')->controller(self::class)->group(function () {
            Route::get('/executions', 'executions')->name('executions');
            Route::get('/executions/download-status', 'downloadStatus')->name('executions.download-status');
            Route::post('/executions/download', 'download')->name('executions.download');
            Route::post('/executions/delete', 'deleteExecution')->name('executions.delete');
            Route::post('/executions/cleanup-failed', 'cleanupFailed')->name('executions.cleanup-failed');
            Route::post('/executions/cleanup-deleted', 'cleanupDeleted')->name('executions.cleanup-deleted');
            Route::post('/schedules', 'create')->name('schedules.create');
            Route::post('/custom-type', 'customType')->name('custom-type');
            Route::post('/schedules/{backup_uuid}/save', 'save')->name('schedules.save');
            Route::post('/schedules/{backup_uuid}/toggle', 'toggle')->name('schedules.toggle');
            Route::post('/schedules/{backup_uuid}/toggle-s3', 'toggleS3')->name('schedules.toggle-s3');
            Route::post('/schedules/{backup_uuid}/now', 'backupNow')->name('schedules.now');
            Route::post('/schedules/{backup_uuid}/delete', 'deleteSchedule')->name('schedules.delete');
        });
    }

    /**
     * Index::mount(): a project or database that is not found goes to the dashboard, an environment that is not
     * found is a 404, and a database without backups goes to its configuration page. ExecutionHistory::mount()
     * authorizes `view`.
     */
    public function show(Request $request): Response|RedirectResponse
    {
        try {
            $resolved = ConfigurationResource::fromRequest($request);
        } catch (ModelNotFoundException $e) {
            if ($e->getModel() === Environment::class) {
                abort(404);
            }
            if (in_array($e->getModel(), [Project::class, Model::class], true)) {
                return redirect()->route('dashboard');
            }
            throw $e;
        }
        $database = $resolved->resource;
        if (! $database->isBackupSolutionAvailable()) {
            return redirect()->route('project.database.configuration', $resolved->routeParameters());
        }
        $this->authorize('view', $database);

        $selected = $request->query('schedule');

        return $this->render($resolved, $request, is_string($selected) ? $selected : null);
    }

    /**
     * One page of ExecutionHistory (polled every 5 seconds on the first page, like wire:poll.5000ms).
     */
    public function executions(Request $request, string $uuid): JsonResponse
    {
        $database = $this->database($uuid, 'view');

        return response()->json($this->executionsPage($database, $request));
    }

    /**
     * ExecutionHistory::downloadExecution(), like Web\Settings\BackupController::download().
     */
    public function download(Request $request, string $uuid): JsonResponse
    {
        $database = $this->database($uuid, 'manageBackups');
        $execution = $this->execution($database, $request->input('executionUuid'));

        $streamUrl = route('download.backup', $execution->id);
        $server = $execution->local_storage_deleted ? null : $execution->scheduledDatabaseBackup->server();
        $filename = $execution->filename;
        $storage = FileDownloadStorageService::configuredStorage();
        $size = $storage && $server && filled($filename) ? FileDownloadStorageService::hostFileSize($server, $filename) : null;
        if ($size === null || $size > FileDownloadStorageService::MAX_SIZE) {
            return response()->json(['url' => $streamUrl]);
        }

        $downloadId = (string) Str::uuid();
        if (! FileDownloadStorageService::reserveDownload(auth()->id(), $downloadId)) {
            return response()->json(['message' => 'Too many downloads are in progress. Wait for them to finish, then try again.'], 429);
        }
        PrepareFileDownloadJob::dispatch($downloadId, auth()->id(), $server->id, null, $filename, false, basename($filename), $storage->id);

        return SectionResponse::toasts([['info', 'Info', e('Preparing '.basename($filename).'. The download starts when it is ready.')]], ['downloadId' => $downloadId]);
    }

    /**
     * checkDownloads() of PreparesBackupDownloads for one download. A download of another user is never answered.
     */
    public function downloadStatus(Request $request, string $uuid): JsonResponse
    {
        $this->database($uuid, 'manageBackups');
        $downloadId = (string) $request->query('id', '');
        if (! Str::isUuid($downloadId)) {
            return response()->json(['status' => 'pending']);
        }

        $result = Cache::get(PrepareFileDownloadJob::cacheKey($downloadId));
        if (! is_array($result) || ($result['user_id'] ?? null) !== auth()->id()) {
            return response()->json(['status' => 'pending']);
        }
        Cache::forget(PrepareFileDownloadJob::cacheKey($downloadId));

        return $result['status'] === 'ready'
            ? response()->json(['status' => 'ready', 'url' => $result['url']])
            : response()->json(['status' => 'failed', 'message' => $result['message']]);
    }

    /**
     * ExecutionHistory::deleteExecution(): the confirmation dialog with the password step.
     */
    public function deleteExecution(Request $request, string $uuid): JsonResponse
    {
        $database = $this->database($uuid, 'delete');
        $request->validate(['executionUuid' => ['required', 'string'], 'selectedActions' => ['array']]);
        ensurePasswordConfirmation($request->input('password'));
        $execution = $this->execution($database, $request->input('executionUuid'));

        try {
            DeleteDatabaseBackupExecution::run(
                $execution,
                $execution->filename && ! $execution->local_storage_deleted ? $execution->scheduledDatabaseBackup->server() : null,
                in_array('delete_backup_s3', (array) $request->input('selectedActions', []), true),
            );
        } catch (\Throwable $e) {
            return response()->json(['message' => 'Failed to delete backup: '.$e->getMessage()], 500);
        }

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => 'Backup deleted.']]);
    }

    /**
     * ExecutionHistory::cleanupFailed().
     */
    public function cleanupFailed(string $uuid): JsonResponse
    {
        CleanupDatabaseExecutionHistory::run($this->database($uuid, 'delete'));

        return SectionResponse::success('Failed backups cleaned up.');
    }

    /**
     * ExecutionHistory::cleanupDeleted() (a confirmation dialog without a password step).
     */
    public function cleanupDeleted(string $uuid): JsonResponse
    {
        $count = CleanupDatabaseExecutionHistory::deletedLocally($this->database($uuid, 'delete'));

        return response()->json(['toast' => $count > 0
            ? ['type' => 'success', 'title' => 'Success', 'description' => "Cleaned up {$count} backup entries deleted from local storage."]
            : ['type' => 'info', 'title' => 'Info', 'description' => 'No backup entries found that are deleted from local storage.']]);
    }

    /**
     * CreateScheduledBackup::submit(): on success the page opens with the new schedule (?schedule=).
     */
    public function create(Request $request, string $uuid): JsonResponse
    {
        $database = $this->database($uuid, 'manageBackups');
        if ($database instanceof ServiceDatabase && (! $database->isBackupSolutionAvailable() || $database->is_removed_from_compose)) {
            // CreateScheduledBackup of a service or Compose application offers only the databases with a backup
            // solution that are still in the Compose file.
            $message = 'Select a database of this resource that supports scheduled backups.';

            return response()->json(['message' => $message, 'errors' => ['selectedDatabaseUuid' => [$message]]], 422);
        }
        if (! $database->isBackupSolutionAvailable()) {
            return SectionResponse::error('Scheduled backups are not supported for this database type.');
        }
        $frequency = $request->input('frequency');
        // validate() inside the try of submit(): handleError() shows the message as an error toast.
        if (! is_string($frequency) || blank($frequency)) {
            return SectionResponse::error('The frequency field is required.');
        }
        if (! validate_cron_expression($frequency)) {
            return SectionResponse::error('Invalid Cron / Human expression.');
        }

        try {
            $backup = CreateDatabaseBackupSchedule::run($database, $frequency);
        } catch (\Throwable $e) {
            return SectionResponse::error($e->getMessage());
        }

        if ($database instanceof ServiceDatabase && $database->isOfApplication()) {
            return response()->json(['redirect' => route('project.application.backup.index', [
                ...self::applicationParameters($database->application),
                'backup_uuid' => $backup->uuid,
            ], absolute: false)]);
        }
        if ($database instanceof ServiceDatabase) {
            $service = $database->service;

            return response()->json(['redirect' => route('project.service.volume-backups.index', [
                'project_uuid' => $service->project()->uuid,
                'environment_uuid' => $service->environment->uuid,
                'service_uuid' => $service->uuid,
                'backup_uuid' => $backup->uuid,
            ], absolute: false)]);
        }

        return response()->json(['redirect' => route('project.database.backup.index', [
            'project_uuid' => $database->project()->uuid,
            'environment_uuid' => $database->environment->uuid,
            'database_uuid' => $database->uuid,
            'schedule' => $backup->uuid,
        ], absolute: false)]);
    }

    /**
     * ScheduledBackups::setCustomType() of a migrated service database without a type.
     */
    public function customType(Request $request, string $uuid): JsonResponse
    {
        $database = $this->database($uuid, 'update');
        $request->validate(['custom_type' => ['required', 'string', 'in:mysql,mariadb,postgresql,mongodb']]);

        try {
            $database->custom_type = $request->input('custom_type');
            $database->save();
        } catch (\Throwable $e) {
            return SectionResponse::error($e->getMessage());
        }

        return SectionResponse::success('Database type set.');
    }

    /**
     * submit(), instantSave(), and updatedS3StorageIds() of BackupEdit: saves every field of the form.
     */
    public function save(Request $request, string $uuid, string $backup_uuid): Response
    {
        [$resolved, $backup] = $this->schedule($uuid, $backup_uuid, 'manageBackups');

        return $this->saveSchedule($request, $resolved, $backup, DatabaseBackupScheduleForm::input($request));
    }

    /**
     * BackupEdit::toggleEnabled().
     */
    public function toggle(Request $request, string $uuid, string $backup_uuid): Response
    {
        [$resolved, $backup] = $this->schedule($uuid, $backup_uuid, 'manageBackups');
        try {
            $enabled = ToggleDatabaseBackupSchedule::run($backup);
        } catch (\Throwable $e) {
            return $this->respond($request, $resolved, $backup, 'error', $e->getMessage());
        }

        return $this->respond($request, $resolved, $backup, 'success', $enabled ? 'Backup enabled.' : 'Backup disabled.');
    }

    /**
     * BackupEdit::toggleS3(): turns S3 on or off and saves the other fields of the form with it.
     */
    public function toggleS3(Request $request, string $uuid, string $backup_uuid): Response
    {
        [$resolved, $backup] = $this->schedule($uuid, $backup_uuid, 'manageBackups');
        $input = DatabaseBackupScheduleForm::input($request);
        $availableIds = SaveDatabaseBackupSchedule::availableS3StorageIds($backup);
        $selected = collect($input['s3_storage_ids'])->map(fn ($id): int => (int) $id)->filter(fn (int $id): bool => $availableIds->contains($id));
        if (! $input['save_s3'] && $selected->isEmpty()) {
            return $this->respond($request, $resolved, $backup, 'error', 'Select a usable S3 storage before enabling S3 backups.');
        }
        $input['save_s3'] = ! $input['save_s3'];
        $input['disable_local_backup'] = $input['save_s3'] && $input['disable_local_backup'];

        return $this->saveSchedule($request, $resolved, $backup, $input);
    }

    /**
     * "Back up now" of the schedule list (ScheduledBackups::backupNow(), JSON) and of the schedule dialog
     * (BackupNowButton, the page props). A standalone database shows the run in the executions on the same page; a
     * service database goes to the backups page of the service without the dialog (ManagesDatabaseBackup redirects
     * to the executions route of the service database, which redirects there).
     */
    public function backupNow(Request $request, string $uuid, string $backup_uuid): Response|JsonResponse|RedirectResponse
    {
        [$resolved, $backup] = $this->schedule($uuid, $backup_uuid, 'manageBackups');
        try {
            $error = QueueDatabaseBackup::run($backup);
        } catch (\Throwable $e) {
            $error = $e->getMessage();
        }
        [$type, $message] = $error !== null ? ['error', $error] : ['success', 'Backup queued. It will be available in a few minutes.'];

        if (! $request->header('X-Inertia')) {
            return SectionResponse::toasts([[$type, ucfirst($type), e($message)]]);
        }
        if ($error === null && $resolved->type !== 'database') {
            Inertia::flash('toast', ['type' => $type, 'title' => ucfirst($type), 'description' => e($message)]);

            return redirect()->route($this->pageRoute($resolved), $resolved->routeParameters());
        }

        return $this->respond($request, $resolved, $backup, $type, $message);
    }

    /**
     * BackupEdit::delete(): the danger section of the schedule dialog, with the password step. Like the Livewire
     * redirect, the page then opens without the dialog.
     */
    public function deleteSchedule(Request $request, string $uuid, string $backup_uuid): JsonResponse
    {
        [$resolved, $backup] = $this->schedule($uuid, $backup_uuid, 'delete');
        $request->validate(['selectedActions' => ['array']]);
        ensurePasswordConfirmation($request->input('password'));
        $database = $backup->database;
        $selectedActions = (array) $request->input('selectedActions', []);

        try {
            DeleteScheduledDatabaseBackup::run(
                $backup,
                $database instanceof ServiceDatabase ? $database->server() : $database->destination?->server,
                deleteLocalBackups: in_array('delete_associated_backups_locally', $selectedActions, true),
                deleteS3Backups: in_array('delete_associated_backups_s3', $selectedActions, true),
            );
        } catch (\Throwable $e) {
            return response()->json(['message' => 'Failed to delete backup: '.$e->getMessage()], 500);
        }
        auditLog('ui.database.backup_schedule_deleted', [
            'team_id' => $database->team()?->id,
            'database_uuid' => $database->uuid,
            'database_name' => $database->name,
            'backup_uuid' => $backup_uuid,
        ]);

        // A service database: BackupEdit redirects to its backups route, which redirects to the page of the service.
        // A database of a Compose application: the backups page of the application.
        return response()->json(['redirect' => route($this->pageRoute($resolved), $resolved->routeParameters(), absolute: false)]);
    }

    /**
     * The backups page of the database of an endpoint: its own page, or the backups page of its service or Compose
     * application.
     */
    private function pageRoute(ConfigurationResource $resolved): string
    {
        return match ($resolved->type) {
            'service' => 'project.service.volume-backups.index',
            'application' => 'project.application.backup.index',
            default => 'project.database.backup.index',
        };
    }

    /**
     * The route parameters of the backups page of a Compose application (ManagesDatabaseBackup).
     *
     * @return array{project_uuid: string, environment_uuid: string, application_uuid: string}
     */
    private static function applicationParameters(Application $application): array
    {
        return [
            'project_uuid' => $application->project()->uuid,
            'environment_uuid' => $application->environment->uuid,
            'application_uuid' => $application->uuid,
        ];
    }

    /**
     * @param  array<string, mixed>  $input
     */
    private function saveSchedule(Request $request, ConfigurationResource $resolved, ScheduledDatabaseBackup $backup, array $input): Response
    {
        try {
            $changedFields = SaveDatabaseBackupSchedule::run($backup, $input, $request->user());
        } catch (ValidationException $e) {
            // Like BackupEdit: the S3 check marks its field; a failed validation is only the error toast.
            $errors = isset($e->errors()['s3_storage_ids']) ? ['s3_storage_ids' => $e->errors()['s3_storage_ids'][0]] : [];

            return $this->respond($request, $resolved, $backup, 'error', $e->getMessage(), $errors);
        } catch (\Throwable $e) {
            return $this->respond($request, $resolved, $backup, 'error', $e->getMessage());
        }
        if ($changedFields !== []) {
            $database = $backup->database;
            auditLog('ui.database.backup_schedule_updated', [
                'team_id' => $database?->team()?->id,
                'database_uuid' => $database?->uuid,
                'database_name' => $database?->name,
                'backup_uuid' => $backup->uuid,
                'changed_fields' => $changedFields,
            ]);
        }

        return $this->respond($request, $resolved, $backup, 'success', 'Backup updated successfully.');
    }

    /**
     * The page with a toast (Livewire dispatch('success'|'error', $message)), at the URL of the page that sent the
     * form, with the dialog of $backup.
     *
     * @param  array<string, string>  $errors
     */
    private function respond(Request $request, ConfigurationResource $resolved, ScheduledDatabaseBackup $backup, string $type, string $message, array $errors = []): Response
    {
        Inertia::flash('toast', ['type' => $type, 'title' => ucfirst($type), 'description' => e($message)]);
        $pageUrl = route($this->pageRoute($resolved), $resolved->routeParameters(), absolute: false);
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() && parse_url($referer, PHP_URL_PATH) === $pageUrl
            ? parse_url($referer, PHP_URL_QUERY) : null;
        Inertia::resolveUrlUsing(fn (): string => $pageUrl.($query ? '?'.$query : ''));

        if ($resolved->type === 'service') {
            return app(VolumeBackupController::class)->renderServiceIndex($resolved, $request, $backup->uuid, $errors);
        }
        if ($resolved->type === 'application') {
            return app(VolumeBackupController::class)->renderApplicationIndex($resolved, $request, $backup->uuid, $errors);
        }

        return $this->render($resolved, $request, $backup->uuid, $errors);
    }

    /**
     * @param  array<string, string>  $errors
     */
    private function render(ConfigurationResource $resolved, Request $request, ?string $selectedBackupUuid, array $errors = []): Response
    {
        $database = $resolved->resource;
        $routeName = 'project.database.backup.index';
        $user = $request->user();
        $layoutParameters = ['uuid' => $database->uuid];

        $props = [
            'title' => Str::limit((string) $database->name, 10).' > Backups | Coolify',
            'layout' => fn () => ResourceLayout::props($resolved, $request, $routeName),
            'navContext' => [['depth' => 0, 'label' => 'Dashboard', 'backTitle' => 'Back to the main menu', 'name' => $database->name]],
            'breadcrumbs' => fn () => ResourceLayout::breadcrumbs($resolved),
            'database' => fn (): array => [
                'name' => (string) $database->name,
                'uuid' => $database->uuid,
                'isRunning' => str($database->status)->startsWith('running'),
                'needsCustomType' => (bool) data_get($database, 'is_migrated') && blank(data_get($database, 'custom_type')),
            ],
            'can' => fn (): array => [
                'update' => $user->can('update', $database),
                'manageBackups' => $user->can('manageBackups', $database),
                'delete' => $user->can('delete', $database),
            ],
            'schedules' => fn (): array => $this->schedules($database),
            'executions' => fn (): array => $this->executionsPage($database, null),
            // The state endpoint of components/database-import/DatabaseImport.svelte.
            'import' => fn (): array => [
                'url' => route('database.import.state', ['kind' => 'database', 'uuid' => $database->uuid], absolute: false),
            ],
            'backup' => fn (): ?array => self::scheduleDialog($database, $selectedBackupUuid),
            'urls' => fn (): array => [
                'create' => route('database.backups.schedules.create', $layoutParameters, absolute: false),
                'customType' => route('database.backups.custom-type', $layoutParameters, absolute: false),
                'backupNow' => route('database.backups.schedules.now', [...$layoutParameters, 'backup_uuid' => '__backup__'], absolute: false),
                'executions' => route('database.backups.executions', $layoutParameters, absolute: false),
                'deleteExecution' => route('database.backups.executions.delete', $layoutParameters, absolute: false),
                'download' => route('database.backups.executions.download', $layoutParameters, absolute: false),
                'downloadStatus' => route('database.backups.executions.download-status', $layoutParameters, absolute: false),
                'cleanupFailed' => route('database.backups.executions.cleanup-failed', $layoutParameters, absolute: false),
                'cleanupDeleted' => route('database.backups.executions.cleanup-deleted', $layoutParameters, absolute: false),
            ],
            'errors' => (object) $errors,
        ];

        return Inertia::render('Resource/DatabaseBackups', $props);
    }

    /**
     * The rows of livewire/project/database/scheduled-backups.blade.php.
     *
     * @return list<array<string, mixed>>
     */
    private function schedules(Model $database): array
    {
        $database->load([
            'scheduledBackups' => fn ($query) => $query->withCount('executions')->with([
                's3',
                's3Storages',
                'latest_log' => fn ($query) => $query->limit(1),
            ]),
        ]);

        return $database->scheduledBackups->map(function (ScheduledDatabaseBackup $backup): array {
            $latestExecution = $backup->latest_log;
            $latestStatus = $latestExecution?->status;
            $s3Storages = $backup->s3Storages->isNotEmpty() ? $backup->s3Storages : collect([$backup->s3])->filter();
            [$statusLabel, $statusType] = match ($latestStatus) {
                'running' => ['In progress', 'warning'],
                'success' => ['Success', 'success'],
                'failed' => ['Failed', 'error'],
                default => [$backup->enabled ? 'Waiting' : 'Disabled', 'neutral'],
            };

            return [
                'uuid' => $backup->uuid,
                'frequency' => (string) $backup->frequency,
                'enabled' => (bool) $backup->enabled,
                'hasLatest' => (bool) $latestStatus,
                'statusLabel' => $statusLabel,
                'statusType' => $statusType,
                's3' => [
                    'enabled' => (bool) $backup->save_s3,
                    'names' => $s3Storages->pluck('name')->values()->all(),
                    'tooltip' => $backup->save_s3 && $s3Storages->isNotEmpty()
                        ? 'S3 storage: '.$s3Storages->map(fn ($s3) => $s3->name.' ('.($s3->isS3() ? 'bucket: '.$s3->bucket : $s3->type->label()).')')->join(', ')
                        : null,
                ],
                'lastRun' => $latestExecution?->finished_at?->diffForHumans() ?? ($latestStatus === 'running' ? 'Running now' : 'Never'),
                'executionsCount' => (int) $backup->executions_count,
            ];
        })->values()->all();
    }

    /**
     * The schedule dialog (BackupEdit in the modal of ScheduledBackups) of a schedule of this database, or null.
     *
     * @return array<string, mixed>|null
     */
    public static function scheduleDialog(Model $database, ?string $backupUuid): ?array
    {
        if ($backupUuid === null) {
            return null;
        }
        $backup = $database->scheduledBackups()->where('uuid', $backupUuid)->first();
        if (! $backup) {
            return null;
        }
        $parameters = ['uuid' => $database->uuid, 'backup_uuid' => $backup->uuid];

        return [
            ...DatabaseBackupScheduleForm::props($backup),
            'selection' => self::selection($backup),
            'deleteCheckboxes' => [
                ['id' => 'delete_associated_backups_locally', 'label' => __('database.delete_backups_locally')],
                ['id' => 'delete_associated_backups_s3', 'label' => 'All backups will be permanently deleted (associated with this backup job) from every S3 storage of this schedule.'],
            ],
            'urls' => [
                'schedule' => route('database.backups.schedules.save', $parameters, absolute: false),
                'toggle' => route('database.backups.schedules.toggle', $parameters, absolute: false),
                'toggleS3' => route('database.backups.schedules.toggle-s3', $parameters, absolute: false),
                'backupNow' => route('database.backups.schedules.now', $parameters, absolute: false),
                'delete' => route('database.backups.schedules.delete', $parameters, absolute: false),
                'storages' => route('storage.index', absolute: false),
            ],
        ];
    }

    /**
     * The database selection of backup-edit/general.blade.php for the type of the database.
     *
     * @return array{kind: 'list'|'input', label: string, helper: string}|null
     */
    private static function selection(ScheduledDatabaseBackup $backup): ?array
    {
        $database = $backup->database;
        $serviceEngine = $database instanceof ServiceDatabase ? ServiceDatabase::backupEngineOfType($database->databaseType()) : null;
        $isServiceSqlDatabase = in_array($serviceEngine, ['postgres', 'mysql', 'mariadb'], true);

        return match (true) {
            $backup->database_type === StandalonePostgresql::class && $backup->database_id !== 0,
            $backup->database_type === StandaloneMysql::class,
            $backup->database_type === StandaloneMariadb::class,
            $isServiceSqlDatabase => ['kind' => 'list', 'label' => 'Databases to back up', 'helper' => $isServiceSqlDatabase
                ? 'Add one or more database names. Leave empty to back up the database that the container env names.'
                : 'Add one or more database names. Leave empty to include the default database.'],
            $backup->database_type === StandaloneMongodb::class => ['kind' => 'input', 'label' => 'Databases to include',
                'helper' => 'Use database:collection1,collection2|database2 to exclude selected collections. Leave empty to include all databases and collections.'],
            $backup->database_type === StandaloneClickhouse::class => ['kind' => 'input', 'label' => 'Databases to back up',
                'helper' => 'Comma-separated database names. Leave empty to include the default database.'],
            $backup->database_type === StandaloneInfluxdb::class => ['kind' => 'input', 'label' => 'Bucket to back up',
                'helper' => 'The InfluxDB bucket name. Leave empty to back up the default bucket.'],
            $serviceEngine === 'cassandra' => [
                'kind' => 'input', 'label' => 'Keyspaces to back up',
                'helper' => 'Comma-separated keyspace names. Leave empty to back up every keyspace except the system keyspaces.',
            ],
            $backup->database_type === StandaloneSqlite::class => ['kind' => 'input', 'label' => 'Database files to back up',
                'helper' => 'Comma-separated file names inside the data volume. Leave empty to back up every configured file.'],
            default => null,
        };
    }

    /**
     * ExecutionHistory::render(): one page of the executions of every schedule of the database. The query (page,
     * perPage, sort) of the request, or the first page.
     *
     * @return array<string, mixed>
     */
    private function executionsPage(Model $database, ?Request $request): array
    {
        $perPage = max(1, min(100, (int) ($request?->integer('perPage') ?: 10)));
        $sort = (string) $request?->query('sort', 'started_desc');
        $sort = in_array($sort, self::SORTS, true) ? $sort : 'started_desc';
        $page = max(1, (int) ($request?->integer('page') ?: 1));

        $paginator = $this->executionQuery($database, $sort)->paginate($perPage, page: $page);
        if ($paginator->currentPage() > $paginator->lastPage()) {
            $paginator = $this->executionQuery($database, $sort)->paginate($perPage, page: $paginator->lastPage());
        }

        $server = $database instanceof ServiceDatabase ? $database->server() : $database->destination?->server;
        $canReadOutput = auth()->user()?->can('viewSensitive', $database) ?? false;
        $secrets = null;
        $teamId = $database->team()?->id;
        $rows = $paginator->getCollection()->map(function (ScheduledDatabaseBackupExecution $execution) use ($database, $server, $canReadOutput, &$secrets, $teamId): array {
            $s3Label = fn ($replica): string => $replica->s3?->team_id === $teamId
                ? $replica->s3->name.' ('.($replica->s3->isS3() ? 'bucket: '.$replica->s3->bucket : $replica->s3->type->label()).')'
                : 'Unavailable';
            $s3Storages = $execution->s3Replicas->map($s3Label)->implode(', ');
            $startedAt = $execution->created_at;
            $finishedAt = Carbon::parse($execution->finished_at ?? $execution->updated_at);
            $status = (string) $execution->status;

            return [
                'id' => $execution->id,
                'uuid' => $execution->uuid,
                'schedule' => (string) $execution->scheduledDatabaseBackup->frequency,
                's3Names' => $execution->s3Replicas->map(fn ($replica): string => $replica->s3?->team_id === $teamId ? $replica->s3->name : 'Unavailable')->values()->all(),
                's3Tooltip' => $s3Storages === '' ? null : 'S3 storage: '.$s3Storages,
                'status' => $status,
                'statusLabel' => (string) str($status)->headline(),
                'statusType' => match ($status) {
                    'success' => 'success',
                    'failed' => 'error',
                    'running' => 'warning',
                    default => 'neutral',
                },
                'startedAt' => formatDateInServerTimezone($startedAt, $server),
                'startedAgo' => $startedAt->diffForHumans(),
                'finishedAt' => formatDateInServerTimezone($finishedAt, $server),
                'finishedAgo' => $finishedAt->diffForHumans(),
                'duration' => calculateDuration($startedAt, $finishedAt),
                'runningFor' => $status === 'running' ? calculateDuration($startedAt, now()) : null,
                'size' => $execution->size ? formatBytes((int) $execution->size) : '-',
                'message' => $canReadOutput
                    ? $execution->redactedMessage($secrets ??= ScheduledDatabaseBackupExecution::messageRedactionSecretsFor($database instanceof ServiceDatabase ? $database->owner() : $database))
                    : null,
                'filename' => filled($execution->filename) ? $execution->filename : null,
                'localStorageDeleted' => (bool) $execution->local_storage_deleted,
                'hasLiveS3Copies' => $execution->s3Replicas->contains(fn ($replica) => $replica->s3_uploaded === true && ! $replica->s3_storage_deleted),
                'downloadUrl' => $status === 'success' && $execution->isDownloadable() ? route('download.backup', $execution->id) : null,
            ];
        });

        return [
            'rows' => $rows->values()->all(),
            'total' => $paginator->total(),
            'from' => $paginator->firstItem() ?? 0,
            'to' => $paginator->lastItem() ?? 0,
            'currentPage' => $paginator->currentPage(),
            'lastPage' => $paginator->lastPage(),
            'perPage' => $perPage,
            'sort' => $sort,
            's3Downloads' => FileDownloadStorageService::configuredStorage() !== null,
        ];
    }

    /**
     * ExecutionHistory::executionQuery().
     *
     * @return Builder<ScheduledDatabaseBackupExecution>
     */
    private function executionQuery(Model $database, string $sort): Builder
    {
        [$column, $direction] = explode('_', $sort, 2);
        abort_unless(in_array($column, self::SORT_COLUMNS, true) && in_array($direction, ['asc', 'desc'], true), 400);

        return CleanupDatabaseExecutionHistory::executions($database)
            ->with(['scheduledDatabaseBackup', 's3Replicas.s3'])
            ->when($column === 'schedule', fn ($query) => $query->orderBy(
                ScheduledDatabaseBackup::query()->select('frequency')
                    ->whereColumn('scheduled_database_backups.id', 'scheduled_database_backup_executions.scheduled_database_backup_id'),
                $direction,
            ))
            ->when($column === 'status', fn ($query) => $query->orderBy('status', $direction))
            ->when($column === 'size', fn ($query) => $query->orderByRaw("CAST(NULLIF(size, '') AS BIGINT) {$direction}"))
            ->orderBy('created_at', $column === 'started' ? $direction : 'desc')
            ->orderByDesc('id');
    }

    /**
     * The database of an endpoint (in a team of the user), after $ability on it.
     */
    private function database(string $uuid, string $ability): Model
    {
        [, $database] = $this->lookup($uuid);
        $this->authorize($ability, $database);

        return $database;
    }

    /**
     * The page of the database (the standalone database, or the service or Compose application of a service
     * database) and the database. A service database is found only in a service or application of a team of the
     * user, like ConfigurationResource::fromUuid().
     *
     * @return array{0: ConfigurationResource, 1: Model}
     */
    private function lookup(string $uuid): array
    {
        $user = auth()->user();
        try {
            $resolved = ConfigurationResource::fromUuid('database', $uuid, $user);

            return [$resolved, $resolved->resource];
        } catch (ModelNotFoundException) {
        }

        $teamIds = $user->teams()->pluck('teams.id');
        $database = ServiceDatabase::query()
            ->where('uuid', $uuid)
            ->where(fn ($query) => $query
                ->whereHas('service.environment.project', fn ($project) => $project->whereIn('team_id', $teamIds))
                ->orWhereHas('application.environment.project', fn ($project) => $project->whereIn('team_id', $teamIds)))
            ->first();
        abort_unless($database !== null, 404);
        try {
            return $database->isOfApplication()
                ? [ConfigurationResource::fromUuid('application', $database->application->uuid, $user), $database]
                : [ConfigurationResource::fromUuid('service', $database->service->uuid, $user), $database];
        } catch (ModelNotFoundException) {
            abort(404);
        }
    }

    /**
     * A schedule of the database of an endpoint, after $ability on the database.
     *
     * @return array{0: ConfigurationResource, 1: ScheduledDatabaseBackup}
     *
     * @throws AuthorizationException
     */
    private function schedule(string $uuid, string $backupUuid, string $ability): array
    {
        [$resolved, $database] = $this->lookup($uuid);
        $this->authorize($ability, $database);
        $backup = $database->scheduledBackups()->where('uuid', $backupUuid)->first();
        abort_unless($backup !== null, 404);

        return [$resolved, $backup];
    }

    private function execution(Model $database, mixed $executionUuid): ScheduledDatabaseBackupExecution
    {
        $execution = is_string($executionUuid)
            ? CleanupDatabaseExecutionHistory::executions($database)->with('scheduledDatabaseBackup')->where('uuid', $executionUuid)->first()
            : null;
        abort_unless($execution !== null, 404);

        return $execution;
    }
}
