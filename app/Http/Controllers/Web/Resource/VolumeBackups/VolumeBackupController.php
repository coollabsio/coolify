<?php

namespace App\Http\Controllers\Web\Resource\VolumeBackups;

use App\Actions\Shared\DeleteScheduledVolumeBackup;
use App\Actions\VolumeBackup\CleanupVolumeBackupExecutions;
use App\Actions\VolumeBackup\CreateVolumeBackupSchedule;
use App\Actions\VolumeBackup\DeleteVolumeBackupExecution;
use App\Actions\VolumeBackup\QueueVolumeBackup;
use App\Actions\VolumeBackup\RetryVolumeBackupRecovery;
use App\Actions\VolumeBackup\SaveVolumeBackupSchedule;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Database\DatabaseBackupsController;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\ResourceConfigurationController;
use App\Http\Controllers\Web\Resource\ResourceLayout;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Jobs\DatabaseBackupJob;
use App\Jobs\PrepareFileDownloadJob;
use App\Models\Application;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledVolumeBackup;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceDatabase;
use App\Services\FileDownloadStorageService;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;
use Symfony\Component\HttpKernel\Exception\HttpException;
use Throwable;

/**
 * The Svelte (Inertia) version of the storage backup pages of applications and services:
 * Livewire Project\Application\Backup\{Index,Show} (with Backup\Create and Shared\Storages\VolumeBackups) and
 * Project\Service\VolumeBackup\{Index,Show} (with VolumeBackup\Create, VolumeBackups in the schedule dialog, and
 * Service\BackupExecutions). The pages render inside the resource layout (components/resource/ResourceLayout.svelte).
 *
 * The resource is looked up like the Livewire mount() (ConfigurationResource: project of the current team, its
 * environment, the resource), and every endpoint checks the policy of the Livewire method it replaces: `view` for
 * the pages and lists, `update` to create, change, run, retry, and download, `delete` to delete a schedule or an
 * execution (with the password confirmation) and to clean up executions. A schedule is looked up only among the
 * volumes and directories of the resource. The polled lists are not under project/{project_uuid}
 * (SwitchToResourceTeam), see routes().
 */
class VolumeBackupController extends Controller
{
    /**
     * The mutation routes inside the route group of an application or a service (relative to the resource).
     */
    public static function routes(string $type): void
    {
        [$prefix, $name] = $type === 'application'
            ? ['/backups', 'project.application.backup']
            : ['/storage-backups', 'project.service.volume-backups'];

        Route::post($prefix, [self::class, 'create'])->name("{$name}.create");
        Route::prefix("{$prefix}/{backup_uuid}")->name("{$name}.")->group(function (): void {
            Route::post('/settings', [self::class, 'save'])->name('settings');
            Route::post('/toggle', [self::class, 'toggle'])->name('toggle');
            Route::post('/toggle-s3', [self::class, 'toggleS3'])->name('toggle-s3');
            Route::post('/run', [self::class, 'backupNow'])->name('run');
            Route::post('/delete', [self::class, 'destroy'])->name('destroy');
            Route::post('/executions/cleanup-failed', [self::class, 'cleanupFailed'])->name('cleanup-failed');
            Route::post('/executions/cleanup-deleted', [self::class, 'cleanupDeleted'])->name('cleanup-deleted');
            Route::post('/executions/retry', [self::class, 'retryRecovery'])->name('retry');
            Route::post('/executions/delete', [self::class, 'deleteExecution'])->name('delete-execution');
            Route::post('/executions/download', [self::class, 'download'])->name('download');
        });
        if ($type === 'service') {
            Route::post('/storage-backups/run-now', [self::class, 'serviceBackupNow'])->name('project.service.volume-backups.run-schedule');
        }
    }

    /**
     * The polled reads, outside project/{project_uuid}: like a mounted Livewire component they keep working after a
     * team switch in another tab (the resource is looked up in the teams of the user).
     */
    public static function readRoutes(): void
    {
        Route::prefix('resources/volume-backups/{type}/{uuid}')->whereIn('type', ['application', 'service'])->name('resource.volume-backups.')->group(function (): void {
            Route::get('/schedules/{backup_uuid}/executions', [self::class, 'executions'])->name('executions');
            Route::get('/download-status', [self::class, 'downloadStatus'])->name('download-status');
            Route::get('/service-executions', [ServiceBackupExecutions::class, 'index'])->name('service-executions');
            Route::post('/service-executions/download', [ServiceBackupExecutions::class, 'download'])->name('service-executions.download');
        });
    }

    /**
     * Livewire Project\Application\Backup\Index: the storage schedules of the application, and for a Docker Compose
     * application also the schedules of its database containers, their dialog (?backup_uuid=, the #[Url] of the
     * Livewire component), and the executions of every schedule (Project\Service\BackupExecutions).
     */
    public function applicationIndex(Request $request): Response|RedirectResponse
    {
        $resolved = ConfigurationResource::fromRequest($request);
        $this->authorize('view', $resolved->resource);
        // Application\Backup\Index::mount(): an archive site has no backups page.
        if (! $resolved->resource->hasConfigurationPage('project.application.backup.index')) {
            return redirect()->route('project.application.configuration', $resolved->routeParameters());
        }

        return $this->renderApplicationIndex($resolved, $request, $request->string('backup_uuid')->toString());
    }

    /**
     * The backups page of the application with the dialog of the database schedule $backupUuid ('' for none). The
     * form endpoints of a database schedule (Web\Database\DatabaseBackupsController) answer with it too, with the
     * field errors of the save in `errors`.
     *
     * @param  array<string, string>  $errors
     */
    public function renderApplicationIndex(ConfigurationResource $resolved, Request $request, string $backupUuid, array $errors = []): Response
    {
        $application = $resolved->resource;
        $teamId = $application->team()?->id;
        $canManageBackups = Gate::allows('manageBackups', $application);
        $databaseTargets = $application->databases()->get()->filter(
            fn (ServiceDatabase $database): bool => $database->isBackupSolutionAvailable() && ! $database->is_removed_from_compose,
        );
        $hasBackupTargets = CreateVolumeBackupSchedule::hasTargets($application);
        $readParameters = ['type' => 'application', 'uuid' => $application->uuid];

        return Inertia::render('Resource/ApplicationBackups', [
            ...$this->frame($resolved, $request, 'project.application.backup.index'),
            'title' => Str::limit((string) $application->name, 10).' > Backups | Coolify',
            'search' => $request->string('search')->toString(),
            'isCompose' => $application->build_pack === 'dockercompose',
            'backups' => fn (): array => [
                ...self::applicationDatabaseBackups($application)
                    ->with(['database', 'latest_log', 's3', 's3Storages'])
                    ->withCount('executions')
                    ->latest()
                    ->get()
                    ->map(fn (ScheduledDatabaseBackup $backup): array => VolumeBackupRows::databaseScheduleRow($backup, $teamId))
                    ->all(),
                ...ScheduledVolumeBackup::query()
                    ->with(['backupable', 'latestExecution', 's3', 's3Storages'])
                    ->withCount('executions')
                    ->forApplication($application)
                    ->latest()
                    ->get()
                    ->map(fn (ScheduledVolumeBackup $backup): array => [
                        ...VolumeBackupRows::scheduleRow($backup),
                        'href' => route('project.application.backup.show', [...$resolved->routeParameters(), 'backup_uuid' => $backup->uuid], absolute: false),
                    ])
                    ->all(),
            ],
            'create' => $canManageBackups && $hasBackupTargets ? $this->createProps($resolved) : null,
            // The Persistent Storage page of an application without a volume, a directory, or a database to back up.
            'addStorageUrl' => ! $hasBackupTargets && $databaseTargets->isEmpty() ? route('project.application.persistent-storage', $resolved->routeParameters(), absolute: false) : null,
            // Livewire Project\Database\CreateScheduledBackup of the application: the databases with a backup solution.
            'databaseCreate' => $canManageBackups && $databaseTargets->isNotEmpty() ? [
                'options' => $databaseTargets->map(fn (ServiceDatabase $database): array => [
                    'value' => $database->uuid,
                    'label' => $database->human_name ?: $database->name,
                ])->values()->all(),
                'url' => route('database.backups.schedules.create', ['uuid' => '__database__'], absolute: false),
            ] : null,
            'executions' => fn (): array => ServiceBackupExecutions::page($application, 1, 10, 'started_desc'),
            'executionUrls' => [
                'list' => route('resource.volume-backups.service-executions', $readParameters, absolute: false),
                'download' => route('resource.volume-backups.service-executions.download', $readParameters, absolute: false),
                'downloadStatus' => route('resource.volume-backups.download-status', $readParameters, absolute: false),
            ],
            'backup' => fn (): ?array => $backupUuid === '' ? null : $this->applicationDatabaseSchedule($application, $backupUuid),
            'errors' => (object) $errors,
        ]);
    }

    /**
     * Backup schedules of the database containers in the Compose file of an application.
     *
     * @return Builder<ScheduledDatabaseBackup>
     */
    private static function applicationDatabaseBackups(Application $application): Builder
    {
        return ScheduledDatabaseBackup::query()
            ->where('database_type', (new ServiceDatabase)->getMorphClass())
            ->whereHasMorph('database', [ServiceDatabase::class], fn ($query) => $query->where('application_id', $application->id));
    }

    /**
     * Application Backup\Index::openSchedule(): the props of the dialog of a database schedule of the application
     * (BackupEdit), or a 404.
     *
     * @return array<string, mixed>
     */
    private function applicationDatabaseSchedule(Application $application, string $backupUuid): array
    {
        $this->authorize('manageBackups', $application);
        $databaseBackup = self::applicationDatabaseBackups($application)->with('database')->where('uuid', $backupUuid)->first();
        abort_unless($databaseBackup !== null, 404);
        $database = $databaseBackup->database;
        $this->authorize('view', $database);

        return [
            ...DatabaseBackupsController::scheduleDialog($database, $databaseBackup->uuid),
            'databaseName' => (string) ($database->human_name ?: $database->name),
        ];
    }

    /**
     * Livewire Project\Application\Backup\Show: the general, executions, and danger pages of one schedule.
     */
    public function applicationShow(Request $request): Response
    {
        $resolved = ConfigurationResource::fromRequest($request);
        $application = $resolved->resource;
        $this->authorize('view', $application);
        $backup = $this->findBackup($resolved, (string) $request->route('backup_uuid'));
        $routeName = (string) $request->route()?->getName();
        $section = match ($routeName) {
            'project.application.backup.executions' => 'executions',
            'project.application.backup.danger' => 'danger',
            default => 'general',
        };
        $parameters = [...$resolved->routeParameters(), 'backup_uuid' => $backup->uuid];

        return Inertia::render('Resource/ApplicationBackup', [
            ...$this->frame($resolved, $request, $routeName),
            'title' => Str::limit((string) $application->name, 10).' > Backups | Coolify',
            'navContext' => [
                ['depth' => 0, 'label' => 'Dashboard', 'backTitle' => 'Back to the main menu', 'name' => $application->name],
                ['depth' => 1, 'label' => 'Application', 'backTitle' => 'Back to the application menu', 'name' => 'Backup'],
            ],
            'section' => $section,
            'backupNav' => [
                'back' => route('project.application.backup.index', $resolved->routeParameters(), absolute: false),
                'general' => route('project.application.backup.show', $parameters, absolute: false),
                'executions' => route('project.application.backup.executions', $parameters, absolute: false),
                'danger' => route('project.application.backup.danger', $parameters, absolute: false),
                // The command palette items of components/backup-sidebar.blade.php.
                'searchItems' => settingsSearchItems(['Backup' => [
                    ['label' => 'General', 'route' => 'project.application.backup.show'],
                    ['label' => 'Executions', 'route' => 'project.application.backup.executions'],
                    ['label' => 'Danger Zone', 'route' => 'project.application.backup.danger'],
                ]], $parameters),
            ],
            'schedule' => fn (): array => $this->scheduleProps($resolved, $backup, $section),
        ]);
    }

    /**
     * Livewire Project\Service\VolumeBackup\Index: the database and storage schedules of the service, the executions
     * list, and the schedule dialog (?backup_uuid=, the #[Url] of the Livewire component).
     */
    public function serviceIndex(Request $request): Response
    {
        $resolved = ConfigurationResource::fromRequest($request);
        $this->authorize('view', $resolved->resource);

        return $this->renderServiceIndex($resolved, $request, $request->string('backup_uuid')->toString());
    }

    /**
     * The backups page of the service with the dialog of $backupUuid ('' for none). The form endpoints of a service
     * database schedule (Web\Database\DatabaseBackupsController) answer with it too, with the field errors of the
     * save in `errors`.
     *
     * @param  array<string, string>  $errors
     */
    public function renderServiceIndex(ConfigurationResource $resolved, Request $request, string $backupUuid, array $errors = []): Response
    {
        $service = $resolved->resource;
        $teamId = $service->team()?->id;
        $canUpdate = Gate::allows('update', $service);
        // Livewire VolumeBackup\Index: creating and running schedules needs `manageBackups` (allowed on resources that
        // coolify.json manages); the backup import needs `update`.
        $canManageBackups = Gate::allows('manageBackups', $service);
        $databaseTargets = $service->databases->filter(fn (ServiceDatabase $database): bool => $database->isBackupSolutionAvailable() && ! $database->is_removed_from_compose);

        return Inertia::render('Resource/ServiceBackups', [
            ...$this->frame($resolved, $request, 'project.service.volume-backups.index'),
            'title' => Str::limit((string) $service->name, 10).' > Backups | Coolify',
            'search' => $request->string('search')->toString(),
            'backups' => function () use ($service, $teamId): array {
                $databaseBackups = ScheduledDatabaseBackup::query()
                    ->with(['database', 'latest_log', 's3', 's3Storages'])
                    ->withCount('executions')
                    ->where('database_type', (new ServiceDatabase)->getMorphClass())
                    ->whereHasMorph('database', [ServiceDatabase::class], fn ($query) => $query->where('service_id', $service->id))
                    ->latest()
                    ->get();
                $backups = ScheduledVolumeBackup::query()
                    ->with(['backupable.resource', 'latestExecution', 's3', 's3Storages'])
                    ->withCount('executions')
                    ->forService($service)
                    ->latest()
                    ->get();

                return [
                    ...$databaseBackups->map(fn (ScheduledDatabaseBackup $backup): array => VolumeBackupRows::databaseScheduleRow($backup, $teamId))->all(),
                    ...$backups->map(fn (ScheduledVolumeBackup $backup): array => VolumeBackupRows::scheduleRow($backup, $teamId))->all(),
                ];
            },
            'canUpdate' => $canManageBackups,
            // Livewire Project\Database\CreateScheduledBackup of the service: the databases with a backup solution.
            'databaseCreate' => $canManageBackups && $databaseTargets->isNotEmpty() ? [
                'options' => $databaseTargets->map(fn (ServiceDatabase $database): array => [
                    'value' => $database->uuid,
                    'label' => $database->human_name ?: $database->name,
                ])->values()->all(),
                'url' => route('database.backups.schedules.create', ['uuid' => '__database__'], absolute: false),
            ] : null,
            'create' => $canManageBackups ? $this->createProps($resolved) : null,
            // Livewire Project\Service\ImportBackup (mount() authorizes `update`): the databases that can restore a
            // backup, and the state endpoint of components/database-import/DatabaseImport.svelte for each.
            'import' => $canUpdate ? [
                'options' => $service->databases
                    ->filter(fn (ServiceDatabase $database): bool => ServiceDatabase::backupEngineOfType($database->databaseType()) !== null)
                    ->map(fn (ServiceDatabase $database): array => ['value' => $database->uuid, 'label' => $database->human_name ?: $database->name])
                    ->values()
                    ->all(),
                'url' => route('database.import.state', ['kind' => 'service-database', 'uuid' => '__database__'], absolute: false),
            ] : null,
            'runUrl' => route('project.service.volume-backups.run-schedule', $resolved->routeParameters(), absolute: false),
            'executions' => fn (): array => ServiceBackupExecutions::page($service, 1, 10, 'started_desc'),
            'executionUrls' => [
                'list' => route('resource.volume-backups.service-executions', ['type' => 'service', 'uuid' => $service->uuid], absolute: false),
                'download' => route('resource.volume-backups.service-executions.download', ['type' => 'service', 'uuid' => $service->uuid], absolute: false),
                'downloadStatus' => route('resource.volume-backups.download-status', ['type' => 'service', 'uuid' => $service->uuid], absolute: false),
            ],
            'schedule' => fn (): ?array => $backupUuid === '' ? null : $this->serviceSchedule($resolved, $backupUuid),
            // The dialog of a database schedule (BackupEdit), the `backup` prop of the schedule form of
            // components/settings/backup/BackupSchedule.svelte; `schedule` is null then.
            'backup' => fn (): ?array => $backupUuid === '' ? null : $this->serviceDatabaseSchedule($resolved, $backupUuid),
            'errors' => (object) $errors,
        ]);
    }

    /**
     * Index::openSchedule() of a storage schedule of the service: the schedule of the dialog, or null for a database
     * schedule (serviceDatabaseSchedule()).
     *
     * @return array<string, mixed>|null
     */
    private function serviceSchedule(ConfigurationResource $resolved, string $backupUuid): ?array
    {
        $service = $resolved->resource;
        $this->authorize('manageBackups', $service);
        if (self::serviceDatabaseBackup($service, $backupUuid)) {
            return null;
        }

        $backup = $this->findBackup($resolved, $backupUuid);

        return [
            'kind' => 'storage',
            'uuid' => $backup->uuid,
            'subtitle' => $backup->targetName().' · '.$backup->frequency.' schedule',
            ...$this->scheduleProps($resolved, $backup, 'general'),
        ];
    }

    /**
     * Index::openSchedule() of a database schedule of the service (BackupEdit, whose mount() authorizes `view` on the
     * database): the props of the schedule dialog, or null for a storage schedule.
     *
     * @return array<string, mixed>|null
     */
    private function serviceDatabaseSchedule(ConfigurationResource $resolved, string $backupUuid): ?array
    {
        $service = $resolved->resource;
        $this->authorize('manageBackups', $service);
        $databaseBackup = self::serviceDatabaseBackup($service, $backupUuid);
        if (! $databaseBackup) {
            return null;
        }
        $database = $databaseBackup->database;
        $this->authorize('view', $database);

        return [
            ...DatabaseBackupsController::scheduleDialog($database, $databaseBackup->uuid),
            'databaseName' => (string) ($database->human_name ?: $database->name),
        ];
    }

    /**
     * Livewire Project\Service\VolumeBackup\Show: its mount() sends every schedule page to the backups page.
     */
    public function serviceShow(Request $request): RedirectResponse
    {
        $resolved = ConfigurationResource::fromRequest($request);
        $this->authorize('view', $resolved->resource);
        $this->findBackup($resolved, (string) $request->route('backup_uuid'));
        $query = $request->query('ui') === 'svelte' ? ['ui' => 'svelte'] : [];

        return redirect()->route('project.service.volume-backups.index', [...$resolved->routeParameters(), ...$query]);
    }

    /**
     * The settings and the urls of one schedule (the `schedule` prop of the application backup page and of the
     * schedule dialog of the service backups page).
     *
     * @return array<string, mixed>
     */
    public function scheduleProps(ConfigurationResource $resolved, ScheduledVolumeBackup $backup, string $section): array
    {
        $resource = $resolved->resource;
        $name = $resolved->type === 'application' ? 'project.application.backup' : 'project.service.volume-backups';
        $parameters = [...$resolved->routeParameters(), 'backup_uuid' => $backup->uuid];
        $readParameters = ['type' => $resolved->type, 'uuid' => $resource->uuid];

        return [
            ...VolumeBackupRows::settings($backup->backupable, $resource, $backup),
            'canUpdate' => Gate::allows('manageBackups', $resource),
            'canDelete' => Gate::allows('delete', $resource),
            's3Downloads' => FileDownloadStorageService::configuredStorage() !== null,
            'executions' => $section === 'executions'
                ? VolumeBackupRows::executionsPage($backup, 1, VolumeBackupRows::EXECUTIONS_PER_PAGE, Gate::allows('viewSensitive', $resource))
                : null,
            'urls' => [
                'save' => route("{$name}.settings", $parameters, absolute: false),
                'toggle' => route("{$name}.toggle", $parameters, absolute: false),
                'toggleS3' => route("{$name}.toggle-s3", $parameters, absolute: false),
                'run' => route("{$name}.run", $parameters, absolute: false),
                'destroy' => route("{$name}.destroy", $parameters, absolute: false),
                'cleanupFailed' => route("{$name}.cleanup-failed", $parameters, absolute: false),
                'cleanupDeleted' => route("{$name}.cleanup-deleted", $parameters, absolute: false),
                'retry' => route("{$name}.retry", $parameters, absolute: false),
                'deleteExecution' => route("{$name}.delete-execution", $parameters, absolute: false),
                'download' => route("{$name}.download", $parameters, absolute: false),
                'executions' => route('resource.volume-backups.executions', [...$readParameters, 'backup_uuid' => $backup->uuid], absolute: false),
                'downloadStatus' => route('resource.volume-backups.download-status', $readParameters, absolute: false),
                'storages' => route('storage.index', absolute: false),
            ],
        ];
    }

    /**
     * Backup\Create::submit() and VolumeBackup\Create::submit(): a schedule for a volume or directory of the resource.
     */
    public function create(Request $request): JsonResponse
    {
        $resolved = ConfigurationResource::fromRequest($request);
        $resource = $resolved->resource;
        $this->authorize('manageBackups', $resource);
        $request->validate([
            'targetKey' => ['required', 'string', 'regex:/^(volume|directory):[1-9][0-9]*$/'],
            'frequency' => ['required', 'string'],
        ]);

        $target = CreateVolumeBackupSchedule::target($resource, $request->string('targetKey')->toString());
        if (! $target) {
            return $this->fieldError('targetKey', 'Select a volume or directory owned by this '.$resolved->type.'.');
        }
        $frequency = $request->string('frequency')->toString();
        if (! validate_cron_expression($frequency)) {
            return $this->fieldError('frequency', 'The frequency must be a valid cron or human expression.');
        }

        try {
            $backup = CreateVolumeBackupSchedule::run($resource, $target, $frequency);
        } catch (Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }

        $show = $resource instanceof Service ? 'project.service.volume-backups.show' : 'project.application.backup.show';

        return SectionResponse::toasts(
            [['success', 'Success', $backup->wasRecentlyCreated ? 'Scheduled storage backup created.' : 'Scheduled storage backup updated.']],
            ['redirect' => route($show, [...$resolved->routeParameters(), 'backup_uuid' => $backup->uuid], absolute: false)],
        );
    }

    /**
     * VolumeBackups::save() (the form) and updatedS3StorageIds() (`s3StoragesChanged`).
     */
    public function save(Request $request): JsonResponse
    {
        [$resolved, $backup] = $this->resolve($request, 'manageBackups');
        $settings = $this->validatedSettings($request, $resolved, $backup);
        if ($settings instanceof JsonResponse) {
            return $settings;
        }
        SaveVolumeBackupSchedule::run($backup->backupable, $resolved->resource, $settings, (bool) $backup->enabled);

        return SectionResponse::success($request->boolean('s3StoragesChanged') ? 'S3 storages updated.' : 'Storage backup schedule saved.');
    }

    /**
     * VolumeBackups::toggleEnabled() for a saved schedule.
     */
    public function toggle(Request $request): JsonResponse
    {
        [$resolved, $backup] = $this->resolve($request, 'manageBackups');
        $enabled = ! $backup->enabled;
        SaveVolumeBackupSchedule::setEnabled($backup, $backup->backupable, $resolved->resource, $enabled);

        return SectionResponse::success($enabled ? 'Storage backups enabled.' : 'Storage backups disabled.');
    }

    /**
     * VolumeBackups::toggleS3(): turns S3 on or off and saves the form.
     */
    public function toggleS3(Request $request): JsonResponse
    {
        [$resolved, $backup] = $this->resolve($request, 'manageBackups');
        $storage = $backup->backupable;
        $saveToS3 = $request->boolean('saveToS3');
        if (! $saveToS3 && SaveVolumeBackupSchedule::selectedS3StorageIds($storage, $resolved->resource, (array) $request->input('s3StorageIds', []))->isEmpty()) {
            return SectionResponse::error('Select a usable S3 storage before enabling S3 backups.');
        }

        $request->merge([
            'saveToS3' => ! $saveToS3,
            'disableLocalBackup' => ! $saveToS3 && $request->boolean('disableLocalBackup'),
        ]);
        $settings = $this->validatedSettings($request, $resolved, $backup);
        if ($settings instanceof JsonResponse) {
            return $settings;
        }
        SaveVolumeBackupSchedule::run($storage, $resolved->resource, $settings, (bool) $backup->enabled);

        return SectionResponse::success($settings['saveToS3'] ? 'S3 backups enabled.' : 'S3 backups disabled.');
    }

    /**
     * VolumeBackups::backupNow(): queues a run and opens the executions page.
     */
    public function backupNow(Request $request): JsonResponse
    {
        [$resolved, $backup] = $this->resolve($request, 'manageBackups');
        QueueVolumeBackup::run($backup, $resolved->resource);
        $name = $resolved->type === 'application' ? 'project.application.backup.executions' : 'project.service.volume-backups.executions';

        return SectionResponse::toasts([['success', 'Success', 'Storage backup queued.']], [
            'redirect' => route($name, [...$resolved->routeParameters(), 'backup_uuid' => $backup->uuid], absolute: false),
        ]);
    }

    /**
     * VolumeBackups::delete(): the "Delete schedule" confirmation (password step), optionally with the archives.
     */
    public function destroy(Request $request): JsonResponse
    {
        [$resolved, $backup] = $this->resolve($request, 'delete');
        ensurePasswordConfirmation($request->input('password'));
        $selected = (array) $request->input('selectedActions', []);
        $deleteLocal = in_array('delete_associated_backups_locally', $selected, true);
        $deleteS3 = in_array('delete_associated_backups_s3', $selected, true);

        try {
            $backupUuid = $backup->uuid;
            $storage = $backup->backupable;
            DeleteScheduledVolumeBackup::run($backup, deleteLocalArchives: $deleteLocal, deleteS3Archives: $deleteS3);
            auditLog('ui.volume_backup.schedule_deleted', [
                ...SaveVolumeBackupSchedule::auditContext($storage, $resolved->resource, $backupUuid),
                'delete_local_archives' => $deleteLocal,
                'delete_s3_archives' => $deleteS3,
            ]);
        } catch (Throwable $exception) {
            return response()->json(['message' => 'Could not delete the backup schedule: '.$exception->getMessage()], 500);
        }

        $index = $resolved->type === 'application' ? 'project.application.backup.index' : 'project.service.volume-backups.index';

        return response()->json([
            'toast' => ['type' => 'success', 'title' => 'Success', 'description' => 'Storage backup schedule deleted.'],
            'redirect' => route($index, $resolved->routeParameters(), absolute: false),
        ]);
    }

    /**
     * VolumeBackups::cleanupFailed().
     */
    public function cleanupFailed(Request $request): JsonResponse
    {
        [, $backup] = $this->resolve($request, 'delete');
        $count = CleanupVolumeBackupExecutions::run($backup);

        return $count > 0
            ? SectionResponse::success('Failed backup entries cleaned up.')
            : SectionResponse::toasts([['info', 'Info', 'No safely removable failed backup entries found.']]);
    }

    /**
     * VolumeBackups::cleanupDeleted() (a confirmation dialog without a password step, like the Livewire method).
     */
    public function cleanupDeleted(Request $request): JsonResponse
    {
        [, $backup] = $this->resolve($request, 'delete');
        $count = CleanupVolumeBackupExecutions::deleted($backup);

        return response()->json(['toast' => $count > 0
            ? ['type' => 'success', 'title' => 'Success', 'description' => "Cleaned up {$count} deleted backup entries."]
            : ['type' => 'info', 'title' => 'Info', 'description' => 'No deleted backup entries found.']]);
    }

    /**
     * VolumeBackups::retryRecovery().
     */
    public function retryRecovery(Request $request): JsonResponse
    {
        [$resolved, $backup] = $this->resolve($request, 'manageBackups');
        $request->validate(['executionId' => ['required', 'integer']]);
        $execution = $backup->executions()->whereKey($request->integer('executionId'))->first();

        return RetryVolumeBackupRecovery::run($backup, $execution, $resolved->resource)
            ? SectionResponse::success('Backup recovery queued.')
            : SectionResponse::error('No pending recovery found for this backup execution.');
    }

    /**
     * VolumeBackups::deleteBackup(): the confirmation dialog with the password step.
     */
    public function deleteExecution(Request $request): JsonResponse
    {
        [, $backup] = $this->resolve($request, 'delete');
        $request->validate(['executionId' => ['required', 'integer'], 'selectedActions' => ['array']]);
        ensurePasswordConfirmation($request->input('password'));

        $execution = $backup->executions()->whereKey($request->integer('executionId'))->first();
        if (! $execution) {
            return response()->json(['message' => 'Backup execution not found.'], 404);
        }

        try {
            if (! DeleteVolumeBackupExecution::run($backup, $execution, in_array('delete_backup_s3', (array) $request->input('selectedActions', []), true))) {
                return response()->json(['message' => DeleteVolumeBackupExecution::BUSY_MESSAGE], 409);
            }
        } catch (Throwable $exception) {
            return response()->json(['message' => 'Failed to delete backup: '.$exception->getMessage()], 500);
        }

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => 'Backup deleted.']]);
    }

    /**
     * VolumeBackups::downloadBackup() (PreparesBackupDownloads): the URL to open now, or the id of a download that
     * the instance download S3 storage prepares (poll downloadStatus()).
     */
    public function download(Request $request): JsonResponse
    {
        [, $backup] = $this->resolve($request, 'manageBackups');
        $execution = $backup->executions()->whereKey($request->integer('executionId'))->first();
        if (! $execution) {
            return response()->json(['message' => 'Backup execution not found.'], 404);
        }

        return self::prepareDownload($execution->local_storage_deleted ? null : $backup->server(), $execution->filename, route('download.volume-backup', $execution->id));
    }

    /**
     * checkDownloads() of PreparesBackupDownloads for one download: `pending`, or the URL, or the error. A download
     * that another user started is never answered.
     */
    public function downloadStatus(Request $request, string $type, string $uuid): JsonResponse
    {
        $resolved = ConfigurationResource::fromUuid($type, $uuid, $request->user());
        $this->authorize('manageBackups', $resolved->resource);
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
     * One page of the executions of a schedule (VolumeBackups::render(); the list polls it every 5 seconds).
     */
    public function executions(Request $request, string $type, string $uuid, string $backupUuid): JsonResponse
    {
        $resolved = ConfigurationResource::fromUuid($type, $uuid, $request->user());
        $this->authorize('view', $resolved->resource);
        $backup = $this->findBackup($resolved, $backupUuid);

        return response()->json(VolumeBackupRows::executionsPage(
            $backup,
            $request->integer('page', 1),
            $request->integer('perPage', VolumeBackupRows::EXECUTIONS_PER_PAGE),
            Gate::allows('viewSensitive', $resolved->resource),
        ));
    }

    /**
     * Project\Service\VolumeBackup\Index::backupNow(): "Back up now" of a row (a database or a storage schedule).
     */
    public function serviceBackupNow(Request $request): JsonResponse
    {
        $resolved = ConfigurationResource::fromRequest($request);
        $service = $resolved->resource;
        $this->authorize('view', $service);
        $request->validate(['type' => ['required', 'string', 'in:database,storage'], 'uuid' => ['required', 'string']]);
        $uuid = $request->string('uuid')->toString();

        try {
            if ($request->input('type') === 'database') {
                $databaseBackup = self::serviceDatabaseBackup($service, $uuid);
                abort_unless($databaseBackup, 404);
                $this->authorize('manageBackups', $databaseBackup->database);
                if (! str($databaseBackup->database->status)->startsWith('running')) {
                    return SectionResponse::error('The database must be running to start a backup.');
                }
                DatabaseBackupJob::dispatch($databaseBackup);
            } else {
                $backup = $this->findBackup($resolved, $uuid);
                $this->authorize('manageBackups', $service);
                QueueVolumeBackup::run($backup, $service, audit: false);
            }
        } catch (Throwable $e) {
            if ($e instanceof AuthorizationException || $e instanceof HttpException) {
                throw $e;
            }

            return SectionResponse::error(e($e->getMessage()));
        }

        return SectionResponse::success('Backup queued.');
    }

    /**
     * A database schedule of a database of the service, or null.
     */
    public static function serviceDatabaseBackup(Service $service, string $uuid): ?ScheduledDatabaseBackup
    {
        return ScheduledDatabaseBackup::query()
            ->with('database')
            ->whereUuid($uuid)
            ->where('database_type', (new ServiceDatabase)->getMorphClass())
            ->whereHasMorph('database', [ServiceDatabase::class], fn ($query) => $query->where('service_id', $service->id))
            ->first();
    }

    /**
     * prepareBackupDownload() of PreparesBackupDownloads.
     */
    public static function prepareDownload(?Server $server, ?string $filename, string $streamUrl): JsonResponse
    {
        $storage = FileDownloadStorageService::configuredStorage();
        $size = $storage && $server && filled($filename) ? FileDownloadStorageService::hostFileSize($server, $filename) : null;
        if ($size === null || $size > FileDownloadStorageService::MAX_SIZE) {
            return response()->json(['url' => $streamUrl]);
        }

        $downloadId = (string) Str::uuid();
        if (! FileDownloadStorageService::reserveDownload(auth()->id(), $downloadId)) {
            return SectionResponse::error('Too many downloads are in progress. Wait for them to finish, then try again.');
        }
        PrepareFileDownloadJob::dispatch($downloadId, auth()->id(), $server->id, null, $filename, false, basename($filename), $storage->id);

        return SectionResponse::toasts([['info', 'Info', e('Preparing '.basename($filename).'. The download starts when it is ready.')]], ['downloadId' => $downloadId]);
    }

    /**
     * The props of the resource layout (heading, checker, sidebar, breadcrumbs) of a backup page.
     *
     * @return array<string, mixed>
     */
    public static function frame(ConfigurationResource $resolved, Request $request, string $routeName): array
    {
        return [
            'resource' => ResourceConfigurationController::resourceProp($resolved),
            'layout' => fn () => ResourceLayout::props($resolved, $request, $routeName),
            'navContext' => [['depth' => 0, 'label' => 'Dashboard', 'backTitle' => 'Back to the main menu', 'name' => $resolved->resource->name]],
            'breadcrumbs' => fn () => ResourceLayout::breadcrumbs($resolved),
        ];
    }

    /**
     * The "New scheduled backup" dialog (Backup\Create, VolumeBackup\Create): the targets, and the existing schedule
     * of each target (its frequency, and the page that edits it).
     *
     * @return array<string, mixed>
     */
    public function createProps(ConfigurationResource $resolved): array
    {
        $resource = $resolved->resource;
        $targets = CreateVolumeBackupSchedule::targets($resource);
        $existing = [];
        foreach ($targets as $target) {
            $backup = CreateVolumeBackupSchedule::target($resource, $target['key'])?->scheduledBackups()->first();
            if ($backup) {
                $existing[$target['key']] = [
                    'frequency' => $backup->frequency,
                    'url' => $resource instanceof Application
                        ? route('project.application.backup.show', [...$resolved->routeParameters(), 'backup_uuid' => $backup->uuid], absolute: false)
                        : route('project.service.volume-backups.index', [...$resolved->routeParameters(), 'backup_uuid' => $backup->uuid], absolute: false),
                ];
            }
        }

        return [
            'targets' => $targets->map(fn (array $target): array => ['value' => $target['key'], 'label' => $target['type'].': '.$target['name']])->values()->all(),
            'existing' => (object) $existing,
            'url' => route($resource instanceof Application ? 'project.application.backup.create' : 'project.service.volume-backups.create', $resolved->routeParameters(), absolute: false),
        ];
    }

    /**
     * The resource of the route and its schedule of the route, after the policy check of the Livewire method.
     *
     * @return array{0: ConfigurationResource, 1: ScheduledVolumeBackup}
     */
    private function resolve(Request $request, string $ability): array
    {
        $resolved = ConfigurationResource::fromRequest($request);
        $this->authorize('view', $resolved->resource);
        $backup = $this->findBackup($resolved, (string) $request->route('backup_uuid'));
        $this->authorize($ability, $resolved->resource);

        return [$resolved, $backup];
    }

    /**
     * A schedule of a volume or directory of the resource (scopeForApplication / scopeForService); else 404.
     */
    public function findBackup(ConfigurationResource $resolved, string $uuid): ScheduledVolumeBackup
    {
        $resource = $resolved->resource;

        return ScheduledVolumeBackup::query()
            ->with('backupable.resource')
            ->where('uuid', $uuid)
            ->when($resource instanceof Application, fn ($query) => $query->forApplication($resource))
            ->when($resource instanceof Service, fn ($query) => $query->forService($resource))
            ->when(! $resource instanceof Application && ! $resource instanceof Service, fn ($query) => $query->whereRaw('1 = 0'))
            ->firstOrFail();
    }

    /**
     * VolumeBackups::validateSettings(): the rules, then the frequency and the S3 storages.
     *
     * @return array<string, mixed>|JsonResponse
     */
    private function validatedSettings(Request $request, ConfigurationResource $resolved, ScheduledVolumeBackup $backup): array|JsonResponse
    {
        $request->validate(SaveVolumeBackupSchedule::RULES);
        $settings = $request->only(array_keys(SaveVolumeBackupSchedule::RULES));
        $settings['s3StorageIds'] = (array) ($settings['s3StorageIds'] ?? []);
        $settings['saveToS3'] = $request->boolean('saveToS3');
        $settings['stopDuringBackup'] = $request->boolean('stopDuringBackup');

        $error = SaveVolumeBackupSchedule::validationError($backup->backupable, $resolved->resource, (string) $settings['frequency'], $settings['saveToS3'], $settings['s3StorageIds']);
        if ($error !== null) {
            return $this->fieldError(...$error);
        }
        $settings['disableLocalBackup'] = $settings['saveToS3'] && $request->boolean('disableLocalBackup');

        return $settings;
    }

    private function fieldError(string $field, string $message): JsonResponse
    {
        return response()->json(['message' => $message, 'errors' => [$field => [$message]]], 422);
    }
}
