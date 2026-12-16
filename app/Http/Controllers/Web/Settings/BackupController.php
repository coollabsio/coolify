<?php

namespace App\Http\Controllers\Web\Settings;

use App\Actions\Database\CleanupDatabaseBackupExecutions;
use App\Actions\Database\DeleteDatabaseBackupExecution;
use App\Actions\Database\QueueDatabaseBackup;
use App\Actions\Database\SaveDatabaseBackupSchedule;
use App\Actions\Database\ToggleDatabaseBackupSchedule;
use App\Actions\Settings\ConfigureInstanceBackup;
use App\Http\Controllers\Controller;
use App\Jobs\PrepareFileDownloadJob;
use App\Models\InstanceSettings;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\Server;
use App\Models\StandalonePostgresql;
use App\Services\FileDownloadStorageService;
use Carbon\Carbon;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the instance backup page (Livewire\SettingsBackup) with the parts it embeds:
 * the schedule form (Livewire\Project\Database\BackupEdit), "Back up now" (BackupNowButton), and the executions
 * list (BackupExecutions). Like SettingsBackup::mount(), only an instance admin opens it and calls the endpoints.
 * Each endpoint also checks the authorization of the Livewire method it replaces: `update` on the instance settings
 * for the page settings, `manageBackups` on the instance database for the schedule and downloads, and `delete` on it
 * for the cleanup of executions. Form endpoints answer with the page itself (with a toast) instead of a redirect
 * back, like StorageController; the executions list and its dialogs use JSON.
 */
class BackupController extends Controller
{
    private const EXECUTIONS_PER_PAGE = 10;

    /**
     * @param  array<string, string>  $errors  the field errors of a failed save of the schedule form
     */
    public function show(array $errors = []): Response|RedirectResponse
    {
        if (! isInstanceAdmin()) {
            return redirect()->route('dashboard');
        }
        $server = Server::findOrFail(0);
        // The instance database is always id 0; a team database can also be named coolify-db.
        $database = StandalonePostgresql::find(0);
        $backup = ConfigureInstanceBackup::syncState($server, $database);
        $functional = $server->isFunctional();
        $settings = instanceSettings();

        $props = [
            'title' => 'Instance Backup | Coolify',
            'serverFunctional' => $functional,
            'serverUrl' => route('server.show', [$server->uuid], absolute: false),
            'database' => null,
            'backup' => null,
            'isBackupBeforeUpdateEnabled' => (bool) $settings->is_backup_before_update_enabled,
            'urls' => [
                'configure' => route('settings.backup.configure', absolute: false),
                'description' => route('settings.backup.description', absolute: false),
                'beforeUpdate' => route('settings.backup.before-update', absolute: false),
                'schedule' => route('settings.backup.schedule', absolute: false),
                'toggle' => route('settings.backup.toggle', absolute: false),
                'toggleS3' => route('settings.backup.toggle-s3', absolute: false),
                'backupNow' => route('settings.backup.now', absolute: false),
                'executions' => route('settings.backup.executions', absolute: false),
                'cleanupFailed' => route('settings.backup.executions.cleanup-failed', absolute: false),
                'cleanupDeleted' => route('settings.backup.executions.cleanup-deleted', absolute: false),
                'deleteExecution' => route('settings.backup.executions.delete', absolute: false),
                'download' => route('settings.backup.executions.download', absolute: false),
                'downloadStatus' => route('settings.backup.executions.download-status', absolute: false),
                'storages' => route('storage.index', absolute: false),
            ],
        ];
        if ($functional && $database && $backup && auth()->user()->can('view', $database)) {
            $props['database'] = [
                'name' => $database->name,
                'uuid' => $database->uuid,
                'user' => $database->postgres_user,
                'description' => $database->description,
            ];
            $props['backup'] = $this->scheduleProps($backup);
            $props['executions'] = fn (): array => $this->executionsPage($backup, 0);
        }

        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Settings/Backup', $props);
    }

    /**
     * addCoolifyDatabase() of the Livewire page ("Configure backup").
     */
    public function configure(Request $request): Response|RedirectResponse
    {
        $this->authorizeSettings();
        try {
            ConfigureInstanceBackup::run();
        } catch (\Throwable $e) {
            return $this->respond($request, 'error', $e->getMessage());
        }

        return $this->page($request);
    }

    /**
     * submit() of the "Instance database" card: only the description is saved.
     */
    public function description(Request $request): Response|RedirectResponse
    {
        $this->authorizeSettings();
        $request->validate(['description' => ['nullable', 'string']]);
        try {
            StandalonePostgresql::findOrFail(0)->update(['description' => $request->input('description')]);
        } catch (\Throwable $e) {
            return $this->respond($request, 'error', $e->getMessage());
        }

        return $this->respond($request, 'success', 'Backup updated.');
    }

    /**
     * instantSave() of the "Backup before update" listbox.
     */
    public function beforeUpdate(Request $request): Response|RedirectResponse
    {
        $settings = $this->authorizeSettings();
        $request->validate(['enabled' => ['required', 'boolean']]);
        try {
            $settings->is_backup_before_update_enabled = $request->boolean('enabled');
            $changedFields = auditChangedFields($settings);
            $settings->save();
            if ($changedFields !== []) {
                auditLog('ui.instance.settings.updated', [
                    'team_id' => null,
                    'resource' => 'instance',
                    'section' => 'backup',
                    'changed_fields' => $changedFields,
                ]);
            }
        } catch (\Throwable $e) {
            return $this->respond($request, 'error', $e->getMessage());
        }

        return $this->respond($request, 'success', 'Backup updated.');
    }

    /**
     * submit() and instantSave() of the schedule form (BackupEdit): saves every field of the form.
     */
    public function schedule(Request $request): Response|RedirectResponse
    {
        $backup = $this->instanceBackup('manageBackups');

        return $this->saveSchedule($request, $backup, $this->scheduleInput($request));
    }

    /**
     * toggleEnabled() of the schedule form.
     */
    public function toggle(Request $request): Response|RedirectResponse
    {
        $backup = $this->instanceBackup('manageBackups');
        $enabled = ToggleDatabaseBackupSchedule::run($backup);

        return $this->respond($request, 'success', $enabled ? 'Backup enabled.' : 'Backup disabled.');
    }

    /**
     * toggleS3() of the schedule form: turns S3 on or off and saves the other fields of the form with it.
     */
    public function toggleS3(Request $request): Response|RedirectResponse
    {
        $backup = $this->instanceBackup('manageBackups');
        $input = $this->scheduleInput($request);
        $availableIds = SaveDatabaseBackupSchedule::availableS3StorageIds($backup);
        $selected = collect($input['s3_storage_ids'])->map(fn ($id): int => (int) $id)->filter(fn (int $id): bool => $availableIds->contains($id));
        if (! $input['save_s3'] && $selected->isEmpty()) {
            return $this->respond($request, 'error', 'Select a usable S3 storage before enabling S3 backups.');
        }
        $input['save_s3'] = ! $input['save_s3'];
        $input['disable_local_backup'] = $input['save_s3'] && $input['disable_local_backup'];

        return $this->saveSchedule($request, $backup, $input);
    }

    /**
     * backupNow() of BackupNowButton. The executions list shows the run.
     */
    public function backupNow(Request $request): Response|RedirectResponse
    {
        $backup = $this->instanceBackup('manageBackups');
        $error = QueueDatabaseBackup::run($backup);

        return $error !== null
            ? $this->respond($request, 'error', $error)
            : $this->respond($request, 'success', 'Backup queued. It will be available in a few minutes.');
    }

    /**
     * One page of the executions list (polled every 5 seconds on the first page, like the Livewire list).
     */
    public function executions(Request $request): JsonResponse
    {
        $backup = $this->instanceBackup('view');
        $skip = max(0, $request->integer('skip'));

        return response()->json($this->executionsPage($backup, $skip));
    }

    /**
     * cleanupFailed() of the executions list.
     */
    public function cleanupFailed(): JsonResponse
    {
        $backup = $this->instanceBackup('delete');
        CleanupDatabaseBackupExecutions::run($backup);

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => 'Failed backups cleaned up.']]);
    }

    /**
     * cleanupDeleted() of the executions list (a confirmation dialog without a password check, like the Livewire method).
     */
    public function cleanupDeleted(): JsonResponse
    {
        $backup = $this->instanceBackup('delete');
        $count = CleanupDatabaseBackupExecutions::deletedLocally($backup);

        return response()->json(['toast' => $count > 0
            ? ['type' => 'success', 'title' => 'Success', 'description' => "Cleaned up {$count} backup entries deleted from local storage."]
            : ['type' => 'info', 'title' => 'Info', 'description' => 'No backup entries found that are deleted from local storage.']]);
    }

    /**
     * deleteBackup() of the executions list: the confirmation dialog with the password step.
     */
    public function deleteExecution(Request $request): JsonResponse
    {
        $backup = $this->instanceBackup('delete');
        $request->validate(['executionId' => ['required', 'integer'], 'selectedActions' => ['array']]);
        ensurePasswordConfirmation($request->input('password'));

        $execution = $backup->executions()->whereKey($request->integer('executionId'))->first();
        if (! $execution) {
            return response()->json(['message' => 'Backup execution not found.'], 404);
        }

        try {
            DeleteDatabaseBackupExecution::run($execution, $backup->server(), in_array('delete_backup_s3', (array) $request->input('selectedActions', []), true));
        } catch (\Throwable $e) {
            return response()->json(['message' => 'Failed to delete backup: '.$e->getMessage()], 500);
        }

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => 'Backup deleted.']]);
    }

    /**
     * download_file() of the executions list (PreparesBackupDownloads): the URL to open now, or the id of a download
     * that the instance download S3 storage prepares (poll downloadStatus()).
     */
    public function download(Request $request): JsonResponse
    {
        $backup = $this->instanceBackup('manageBackups');
        $execution = $backup->executions()->whereKey($request->integer('executionId'))->first();
        if (! $execution) {
            return response()->json(['message' => 'Backup execution not found.'], 404);
        }

        $streamUrl = route('download.backup', $execution->id);
        $server = $execution->local_storage_deleted ? null : $backup->server();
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

        return response()->json([
            'downloadId' => $downloadId,
            'toast' => ['type' => 'info', 'title' => 'Info', 'description' => 'Preparing '.basename($filename).'. The download starts when it is ready.'],
        ]);
    }

    /**
     * checkDownloads() of PreparesBackupDownloads for one download: `pending`, or the URL, or the error. A download
     * that another user started is never answered.
     */
    public function downloadStatus(Request $request): JsonResponse
    {
        $this->instanceBackup('manageBackups');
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
     * @param  array<string, mixed>  $input
     */
    private function saveSchedule(Request $request, ScheduledDatabaseBackup $backup, array $input): Response|RedirectResponse
    {
        try {
            $changedFields = SaveDatabaseBackupSchedule::run($backup, $input, $request->user());
        } catch (ValidationException $e) {
            // Livewire shows the message as an error toast and each field error below its field.
            return $this->respond($request, 'error', $e->getMessage(), collect($e->errors())->map(fn (array $messages): string => $messages[0])->all());
        } catch (\Throwable $e) {
            return $this->respond($request, 'error', $e->getMessage());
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

        return $this->respond($request, 'success', 'Backup updated successfully.');
    }

    /**
     * The schedule form fields (BackupEdit::syncData()), in the field names of the form.
     *
     * @return array<string, mixed>
     */
    private function scheduleProps(ScheduledDatabaseBackup $backup): array
    {
        $availableIds = SaveDatabaseBackupSchedule::availableS3StorageIds($backup);
        $selectedIds = $backup->selectedS3Storages()->pluck('id');

        return [
            'uuid' => $backup->uuid,
            'enabled' => (bool) $backup->enabled,
            'frequency' => (string) $backup->frequency,
            'timezone' => (string) data_get($backup->server(), 'settings.server_timezone', 'Instance timezone'),
            'database_backup_retention_amount_locally' => (int) $backup->database_backup_retention_amount_locally,
            'database_backup_retention_days_locally' => (int) $backup->database_backup_retention_days_locally,
            'database_backup_retention_max_storage_locally' => (float) $backup->database_backup_retention_max_storage_locally,
            'database_backup_retention_amount_s3' => (int) $backup->database_backup_retention_amount_s3,
            'database_backup_retention_days_s3' => (int) $backup->database_backup_retention_days_s3,
            'database_backup_retention_max_storage_s3' => (float) $backup->database_backup_retention_max_storage_s3,
            'save_s3' => (bool) $backup->save_s3,
            'disable_local_backup' => (bool) ($backup->disable_local_backup ?? false),
            's3_storage_ids' => ($selectedIds->isNotEmpty() ? $selectedIds : $availableIds->take(1))->map(fn ($id): int => (int) $id)->values()->all(),
            'databases_to_backup' => $backup->databases_to_backup,
            'dump_all' => (bool) $backup->dump_all,
            'timeout' => (int) $backup->timeout,
            'missing_backup_notification_days' => (int) $backup->missing_backup_notification_days,
            // BackupEdit::$availableS3Storages
            's3Storages' => S3Storage::query()->whereKey($availableIds->all())->orderBy('name')->get()
                ->map(fn (S3Storage $storage): array => [
                    'value' => $storage->id,
                    'label' => $storage->name.($storage->is_usable ? '' : ' (unavailable)'),
                ])->values()->all(),
            'canManageBackups' => auth()->user()->can('manageBackups', $backup->database),
            'canDelete' => auth()->user()->can('delete', $backup->database),
            // BackupNowButton: the instance database counts as running (SettingsBackup::mount()).
            'isRunning' => str($backup->database->status)->startsWith('running'),
            's3Downloads' => FileDownloadStorageService::configuredStorage() !== null,
        ];
    }

    /**
     * The submitted schedule form with the types of the rules; wrong types fail the validation of the action.
     *
     * @return array<string, mixed>
     */
    private function scheduleInput(Request $request): array
    {
        $fields = array_keys(SaveDatabaseBackupSchedule::rules());
        $input = collect($request->only($fields))->all();
        $input['s3_storage_ids'] = is_array($request->input('s3_storage_ids')) ? array_values($request->input('s3_storage_ids')) : [];
        foreach (['enabled', 'save_s3', 'disable_local_backup', 'dump_all'] as $key) {
            $input[$key] = filter_var($request->input($key), FILTER_VALIDATE_BOOLEAN, FILTER_NULL_ON_FAILURE);
        }

        return $input;
    }

    /**
     * The rows of BackupExecutions, prepared like livewire/project/database/backup-executions.blade.php.
     *
     * @return array{count: int, skip: int, take: int, executions: list<array<string, mixed>>}
     */
    private function executionsPage(ScheduledDatabaseBackup $backup, int $skip): array
    {
        ['executions' => $executions, 'count' => $count] = $backup->executionsPaginated($skip, self::EXECUTIONS_PER_PAGE);
        $database = $backup->database;
        $server = $database?->destination?->server;
        $canReadOutput = $database && auth()->user()->can('viewSensitive', $database);
        $secrets = $canReadOutput ? ScheduledDatabaseBackupExecution::messageRedactionSecretsFor($database) : [];

        return [
            'count' => $count,
            'skip' => $skip,
            'take' => self::EXECUTIONS_PER_PAGE,
            'executions' => $executions->map(fn (ScheduledDatabaseBackupExecution $execution): array => $this->executionRow($execution, $backup, $server, $canReadOutput, $secrets))->values()->all(),
        ];
    }

    /**
     * @param  array{known: array<int, string>, locked: array<int, string>}|array{}  $secrets
     * @return array<string, mixed>
     */
    private function executionRow(ScheduledDatabaseBackupExecution $execution, ScheduledDatabaseBackup $backup, ?Server $server, bool $canReadOutput, array $secrets): array
    {
        $status = $execution->status;
        [$statusLabel, $statusType] = match ($status) {
            'success' => $execution->s3_uploaded === false ? ['S3 warning', 'warning'] : ['Success', 'success'],
            'running' => ['In progress', 'warning'],
            'failed' => ['Failed', 'error'],
            default => [(string) str($status)->headline(), 'neutral'],
        };
        $finishedAt = Carbon::parse($execution->finished_at ?? $execution->updated_at);
        $replicas = $execution->s3Replicas;
        $hasLiveS3Copies = $replicas->isNotEmpty()
            ? $replicas->contains(fn ($replica) => $replica->s3_uploaded === true && ! $replica->s3_storage_deleted)
            : $execution->s3_uploaded === true && ! $execution->s3_storage_deleted;
        $localDeleted = (bool) $execution->local_storage_deleted;
        $deleteActions = $localDeleted ? ['This backup execution record will be deleted.'] : ['This backup will be permanently deleted from local storage.'];
        $message = $canReadOutput ? $execution->redactedMessage($secrets) : null;

        return [
            'id' => $execution->id,
            'status' => $status,
            'statusLabel' => $statusLabel,
            'statusType' => $statusType,
            'databaseName' => $execution->database_name ?: ($backup->dump_all ? 'All databases' : '-'),
            'filename' => filled($execution->filename) ? $execution->filename : null,
            'basename' => filled($execution->filename) ? basename($execution->filename) : null,
            'title' => 'Started: '.formatDateInServerTimezone($execution->created_at, $server)
                .($status !== 'running' ? "\nEnded: ".formatDateInServerTimezone($execution->finished_at, $server) : ''),
            'runningFor' => $status === 'running' ? calculateDuration($execution->created_at, now()) : null,
            'finishedAt' => formatDateInServerTimezone($finishedAt, $server),
            'finishedAgo' => $finishedAt->diffForHumans(),
            'duration' => calculateDuration($execution->created_at, $finishedAt),
            'size' => $execution->size ? formatBytes((int) $execution->size) : '-',
            'localDeleted' => $localDeleted,
            'replicas' => $replicas->map(fn ($replica): array => [
                'id' => $replica->id,
                'label' => $replica->s3?->name ?? 'Removed S3 storage',
                'status' => $replica->s3_storage_deleted ? 'deleted' : match ($replica->s3_uploaded) {
                    true => null,
                    false => 'failed',
                    default => $status === 'running' ? 'pending' : 'not uploaded',
                },
                'type' => $replica->s3_storage_deleted || $replica->s3_uploaded === null ? 'neutral' : ($replica->s3_uploaded ? 'success' : 'error'),
                'title' => $canReadOutput ? $replica->message : null,
            ])->values()->all(),
            'legacyS3' => $replicas->isEmpty() && $execution->s3_uploaded !== null ? [
                'status' => $execution->s3_storage_deleted ? 'S3 deleted' : ($execution->s3_uploaded ? 'S3' : 'S3 failed'),
                'type' => $execution->s3_storage_deleted ? 'neutral' : ($execution->s3_uploaded ? 'success' : 'error'),
            ] : null,
            'deleteActions' => $deleteActions,
            'deleteCheckboxes' => $hasLiveS3Copies ? [['id' => 'delete_backup_s3', 'label' => 'Delete the selected backup permanently from every S3 storage']] : [],
            'message' => $message,
        ];
    }

    private function authorizeSettings(): InstanceSettings
    {
        abort_unless(isInstanceAdmin(), 403);
        $settings = instanceSettings();
        $this->authorize('update', $settings);

        return $settings;
    }

    /**
     * The schedule of the instance database, after the instance admin check of the page and $ability on the database.
     */
    private function instanceBackup(string $ability): ScheduledDatabaseBackup
    {
        abort_unless(isInstanceAdmin(), 403);
        $database = StandalonePostgresql::find(0);
        abort_unless($database !== null, 404);
        $this->authorize($ability, $database);
        $backup = $database->scheduledBackups()->first();
        abort_unless($backup !== null, 404);

        return $backup;
    }

    /**
     * The toast of a Livewire dispatch('success'|'error', $message): the title is the type, the message the description.
     */
    /**
     * @param  array<string, string>  $errors  field errors of the schedule form
     */
    private function respond(Request $request, string $type, string $message, array $errors = []): Response|RedirectResponse
    {
        Inertia::flash('toast', ['type' => $type, 'title' => ucfirst($type), 'description' => e($message)]);

        return $this->page($request, $errors);
    }

    /**
     * @param  array<string, string>  $errors
     */
    private function page(Request $request, array $errors = []): Response|RedirectResponse
    {
        Inertia::resolveUrlUsing(fn (): string => $this->pageUrl($request));

        return $this->show($errors);
    }

    /**
     * The page URL with the query of the page that sent the form (for example ?ui=svelte).
     */
    private function pageUrl(Request $request): string
    {
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;

        return route('settings.backup', absolute: false).($query ? '?'.$query : '');
    }
}
