<?php

namespace App\Services\Backups;

use App\Enums\BackupCoverageStatus;
use App\Models\Application;
use App\Models\Environment;
use App\Models\Project;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use Carbon\Carbon;
use Cron\CronExpression;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Collection as EloquentCollection;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Collection;
use Throwable;

/**
 * The backup state of the resources of a team, for the team Backups page. Reads only stored schedules and executions.
 *
 * Lists every database that Coolify can back up (standalone, and databases of services), with or without a schedule,
 * and every storage backup schedule. Volumes without a schedule are not listed: most of them hold caches.
 * Only resources the user can see are loaded: the resource models hide the others for members whose access is
 * limited to some projects, and a storage backup shows only when its resource is visible.
 */
final class TeamBackups
{
    /** The engine names of the database types (`type()` without `standalone-`). */
    private const ENGINE_NAMES = [
        'postgresql' => 'PostgreSQL',
        'postgres' => 'PostgreSQL',
        'postgis' => 'PostgreSQL',
        'redis' => 'Redis',
        'mongodb' => 'MongoDB',
        'mongo' => 'MongoDB',
        'mysql' => 'MySQL',
        'mariadb' => 'MariaDB',
        'keydb' => 'KeyDB',
        'dragonfly' => 'Dragonfly',
        'clickhouse' => 'ClickHouse',
        'influxdb' => 'InfluxDB',
        'cassandra' => 'Cassandra',
        'sqlite' => 'SQLite',
    ];

    /**
     * @param  Collection<int, array{key: string, kind: 'database'|'service-database'|'volume', name: string, typeLabel: string, resource: Model, server: ?Server, project: ?Project, environment: ?Environment, schedules: int, enabledSchedules: int, lastSuccessAt: ?Carbon, lastRunAt: ?Carbon, lastRunStatus: ?string, s3: bool, status: BackupCoverageStatus, url: ?string}>  $rows
     */
    private function __construct(public readonly int $teamId, public readonly Collection $rows) {}

    public static function load(int $teamId): self
    {
        $inTeam = fn (Builder $query): Builder => $query->whereRelation('environment.project', 'team_id', $teamId);

        $databases = collect(STANDALONE_DATABASE_MODELS)
            ->flatMap(fn (string $class) => $inTeam($class::query())
                ->with(['environment.project', 'destination.server.settings', 'scheduledBackups'])
                ->get())
            ->values()
            ->each(fn (Model $database) => $database->scheduledBackups->each->setRelation('database', $database));
        $services = $inTeam(Service::query()->select(['id', 'uuid', 'name', 'service_type', 'environment_id', 'destination_type', 'destination_id', 'server_id']))
            ->with(['environment.project', 'destination.server.settings', 'server.settings', 'databases.scheduledBackups'])
            ->get()
            ->keyBy('id')
            ->each(fn (Service $service) => $service->databases->each(fn (ServiceDatabase $database) => $database->scheduledBackups->each->setRelation('database', $database)));
        $volumeSchedules = self::visibleVolumeSchedules($teamId, $databases, $services);

        $databaseRuns = self::runs(
            ScheduledDatabaseBackupExecution::class,
            'scheduled_database_backup_id',
            $databases->flatMap->scheduledBackups->merge($services->flatMap->databases->flatMap->scheduledBackups)->pluck('id'),
            'database_name',
        );
        $volumeRuns = self::runs(ScheduledVolumeBackupExecution::class, 'scheduled_volume_backup_id', $volumeSchedules->pluck('schedule.id'));

        $rows = collect();
        foreach ($databases as $database) {
            if (! $database->isBackupSolutionAvailable()) {
                continue;
            }
            $rows->push(self::row(
                'database',
                $database,
                $database->name,
                self::engineName($database->type()),
                $database->destination?->server,
                $database->environment,
                $database->scheduledBackups,
                $databaseRuns,
                self::route('project.database.backup.index', $database->environment, ['database_uuid' => $database->uuid]),
            ));
        }
        foreach ($services as $service) {
            foreach ($service->databases as $database) {
                if (! $database->isBackupSolutionAvailable()) {
                    continue;
                }
                $rows->push(self::row(
                    'service-database',
                    $database,
                    filled($database->human_name) ? $database->human_name : $database->name,
                    self::engineName($database->databaseType()).' in '.$service->name,
                    self::serviceServer($service),
                    $service->environment,
                    $database->scheduledBackups,
                    $databaseRuns,
                    self::route('project.service.database.backups', $service->environment, ['service_uuid' => $service->uuid, 'stack_service_uuid' => $database->uuid]),
                ));
            }
        }
        foreach ($volumeSchedules as ['schedule' => $schedule, 'owner' => $owner, 'server' => $server, 'environment' => $environment, 'url' => $url]) {
            $rows->push(self::row(
                'volume',
                $owner,
                $schedule->targetName(),
                $schedule->targetType().' of '.$owner->name,
                $server,
                $environment,
                collect([$schedule]),
                $volumeRuns,
                $url,
                'volume-'.$schedule->id,
            ));
        }

        $rows = $rows
            ->reject(fn (array $row): bool => (bool) $row['server']?->isTransferredAway())
            ->sort(fn (array $a, array $b): int => ($a['status']->order() <=> $b['status']->order()) ?: strnatcasecmp($a['name'], $b['name']))
            ->values();

        return new self($teamId, $rows);
    }

    /**
     * @param  'database'|'service-database'|'volume'  $kind
     * @param  Collection<int, ScheduledDatabaseBackup|ScheduledVolumeBackup>  $schedules
     * @param  Collection<int, array{lastRunAt: ?Carbon, lastRunStatus: ?string, names: Collection<string, array{latestId: int, finishedId: ?int, finishedStatus: ?string, finishedS3Uploaded: ?bool, lastSuccessAt: ?Carbon}>}>  $runs  Keyed by schedule ID.
     * @return array{key: string, kind: 'database'|'service-database'|'volume', name: string, typeLabel: string, resource: Model, server: ?Server, project: ?Project, environment: ?Environment, schedules: int, enabledSchedules: int, lastSuccessAt: ?Carbon, lastRunAt: ?Carbon, lastRunStatus: ?string, s3: bool, status: BackupCoverageStatus, url: ?string}
     */
    private static function row(string $kind, Model $resource, string $name, string $typeLabel, ?Server $server, ?Environment $environment, Collection $schedules, Collection $runs, ?string $url, ?string $key = null): array
    {
        $enabled = $schedules->filter(fn (Model $schedule): bool => (bool) $schedule->enabled)->values();
        $scheduleRuns = $schedules->map(fn (Model $schedule): ?array => $runs->get($schedule->id))->filter();
        $lastRun = $scheduleRuns->sortByDesc(fn (array $run) => $run['lastRunAt']?->getTimestamp() ?? 0)->first();
        $s3 = ($enabled->isNotEmpty() ? $enabled : $schedules)->contains(fn (Model $schedule): bool => (bool) $schedule->save_s3);
        $outcomes = $enabled->map(fn (Model $schedule): array => ['schedule' => $schedule, ...self::outcome($schedule, $runs->get($schedule->id))]);

        $status = match (true) {
            $schedules->isEmpty() => BackupCoverageStatus::NotCovered,
            $enabled->isEmpty() => BackupCoverageStatus::Disabled,
            $outcomes->contains('failing', true) => BackupCoverageStatus::Failing,
            $outcomes->contains(fn (array $outcome): bool => self::isStale($outcome['schedule'], $outcome['oldestLastSuccessAt'], $server)) => BackupCoverageStatus::Stale,
            ! $outcomes->contains('succeeded', true) => BackupCoverageStatus::Pending,
            $outcomes->contains(fn (array $outcome): bool => $outcome['schedule']->save_s3 && $outcome['uploadFailing']) => BackupCoverageStatus::UploadFailing,
            ! $enabled->contains(fn (Model $schedule): bool => (bool) $schedule->save_s3) => BackupCoverageStatus::LocalOnly,
            default => BackupCoverageStatus::Healthy,
        };

        return [
            'key' => $key ?? $kind.'-'.$resource->getMorphClass().'-'.$resource->getKey(),
            'kind' => $kind,
            'name' => $name,
            'typeLabel' => $typeLabel,
            'resource' => $resource,
            'server' => $server,
            'project' => $environment?->project,
            'environment' => $environment,
            'schedules' => $schedules->count(),
            'enabledSchedules' => $enabled->count(),
            'lastSuccessAt' => $scheduleRuns->flatMap(fn (array $run) => $run['names']->pluck('lastSuccessAt'))->filter()->max(),
            'lastRunAt' => $lastRun['lastRunAt'] ?? null,
            'lastRunStatus' => $lastRun['lastRunStatus'] ?? null,
            's3' => $s3,
            'status' => $status,
            'url' => $url,
        ];
    }

    /**
     * The state of a schedule from the latest finished execution of each database that it backs up. A run writes one
     * execution for each database, so a successful dump of one database does not hide a failed dump of another. An
     * execution of a name that the schedule does not back up now (a failure of the complete run, or a database removed
     * from the selection) counts for every database.
     *
     * @param  array{lastRunAt: ?Carbon, lastRunStatus: ?string, names: Collection<string, array{latestId: int, finishedId: ?int, finishedStatus: ?string, finishedS3Uploaded: ?bool, lastSuccessAt: ?Carbon}>}|null  $run
     * @return array{failing: bool, uploadFailing: bool, succeeded: bool, oldestLastSuccessAt: ?Carbon} `oldestLastSuccessAt` is null when a database has no successful backup.
     */
    private static function outcome(Model $schedule, ?array $run): array
    {
        $names = $run['names'] ?? collect();
        $active = $schedule instanceof ScheduledDatabaseBackup
            ? $schedule->activeDatabaseNames(fn (): ?string => $names->except([''])->sortByDesc('latestId')->keys()->first())
            : [];
        $shared = $names->except($active)->values();
        $perDatabase = $active === []
            ? collect([$shared])
            : collect($active)->map(fn (string $name): Collection => $names->has($name) ? $shared->concat([$names->get($name)]) : $shared);

        $databases = $perDatabase->map(function (Collection $groups): array {
            $finished = $groups->whereNotNull('finishedId')->sortByDesc('finishedId')->first();

            return [
                'finishedStatus' => $finished['finishedStatus'] ?? null,
                'finishedS3Uploaded' => $finished['finishedS3Uploaded'] ?? null,
                'lastSuccessAt' => $groups->pluck('lastSuccessAt')->filter()->max(),
            ];
        });

        return [
            'failing' => $databases->contains('finishedStatus', 'failed'),
            'uploadFailing' => $databases->contains(fn (array $database): bool => $database['finishedS3Uploaded'] === false),
            'succeeded' => $databases->contains(fn (array $database): bool => $database['lastSuccessAt'] !== null),
            'oldestLastSuccessAt' => $databases->contains(fn (array $database): bool => $database['lastSuccessAt'] === null) ? null : $databases->pluck('lastSuccessAt')->min(),
        ];
    }

    /**
     * True when an enabled schedule has no successful run since its run before the last one, in the timezone of the
     * server. A schedule with a missing backup notification uses that number of days instead. A schedule that is
     * younger than that point is not overdue yet.
     */
    private static function isStale(Model $schedule, ?Carbon $lastSuccessAt, ?Server $server): bool
    {
        $now = now();
        $days = (int) $schedule->missing_backup_notification_days;
        if ($days > 0) {
            $threshold = $now->copy()->subDays($days);
        } else {
            $timezone = data_get($server?->settings, 'server_timezone') ?: config('app.timezone');
            $timezone = validate_timezone($timezone) ? $timezone : config('app.timezone');
            try {
                $cron = new CronExpression(VALID_CRON_STRINGS[$schedule->frequency] ?? (string) $schedule->frequency);
                $threshold = Carbon::instance($cron->getPreviousRunDate($now->copy()->setTimezone($timezone), 1));
            } catch (Throwable) {
                return false;
            }
        }

        if ($schedule->created_at?->isAfter($threshold)) {
            return false;
        }

        return $lastSuccessAt === null || $lastSuccessAt->isBefore($threshold);
    }

    /**
     * The latest run of each schedule, and the latest, latest finished, and latest successful execution of each name in
     * `$nameColumn` (the database of a database backup; one empty name without it), in two queries.
     * `finishedS3Uploaded` is false when the latest finished execution did not upload to every S3 destination, and null
     * when it had no S3 upload.
     *
     * @param  class-string<Model>  $executionClass
     * @param  Collection<int, int>  $scheduleIds
     * @return Collection<int, array{lastRunAt: ?Carbon, lastRunStatus: ?string, names: Collection<string, array{latestId: int, finishedId: ?int, finishedStatus: ?string, finishedS3Uploaded: ?bool, lastSuccessAt: ?Carbon}>}> Keyed by schedule ID.
     */
    private static function runs(string $executionClass, string $foreignKey, Collection $scheduleIds, ?string $nameColumn = null): Collection
    {
        $scheduleIds = $scheduleIds->filter()->unique()->values();
        if ($scheduleIds->isEmpty()) {
            return collect();
        }

        $aggregates = $executionClass::query()->toBase()
            ->whereIn($foreignKey, $scheduleIds)
            ->groupBy(array_filter([$foreignKey, $nameColumn]))
            ->select(array_filter([$foreignKey, $nameColumn]))
            ->selectRaw('max(id) as latest_id')
            ->selectRaw("max(case when status in ('success', 'failed') then id end) as finished_id")
            ->selectRaw("max(case when status = 'success' then created_at end) as last_success_at")
            ->get();
        $executions = $executionClass::query()->toBase()
            ->whereIn('id', $aggregates->pluck('latest_id')->merge($aggregates->pluck('finished_id'))->filter()->unique()->values())
            ->get(['id', 'status', 's3_uploaded', 'created_at'])
            ->keyBy('id');

        return $aggregates->groupBy(fn (object $aggregate): int => (int) $aggregate->{$foreignKey})
            ->map(function (Collection $groups) use ($nameColumn, $executions): array {
                $latest = $executions->get($groups->max('latest_id'));

                return [
                    'lastRunAt' => $latest?->created_at ? Carbon::parse($latest->created_at) : null,
                    'lastRunStatus' => $latest?->status,
                    'names' => $groups->mapWithKeys(function (object $aggregate) use ($nameColumn, $executions): array {
                        $finished = $executions->get($aggregate->finished_id);

                        return [(string) ($nameColumn ? $aggregate->{$nameColumn} : '') => [
                            'latestId' => (int) $aggregate->latest_id,
                            'finishedId' => $finished ? (int) $finished->id : null,
                            'finishedStatus' => $finished?->status,
                            'finishedS3Uploaded' => $finished?->s3_uploaded === null ? null : (bool) $finished->s3_uploaded,
                            'lastSuccessAt' => $aggregate->last_success_at ? Carbon::parse($aggregate->last_success_at) : null,
                        ]];
                    }),
                ];
            });
    }

    /**
     * The storage backup schedules of the team whose resource the user can see, with the context of that resource.
     * Applications and standalone databases come through their scoped models; the parts of a service through the
     * loaded services.
     *
     * @param  Collection<int, Model>  $databases
     * @param  Collection<int, Service>  $services  Keyed by ID.
     * @return Collection<int, array{schedule: ScheduledVolumeBackup, owner: Model, server: ?Server, environment: ?Environment, url: ?string}>
     */
    private static function visibleVolumeSchedules(int $teamId, Collection $databases, Collection $services): Collection
    {
        $schedules = ScheduledVolumeBackup::query()
            ->where('team_id', $teamId)
            ->with('backupable.resource')
            ->get()
            ->filter(fn (ScheduledVolumeBackup $schedule): bool => $schedule->targetResource() !== null);

        $databasesByKey = $databases->keyBy(fn (Model $database): string => $database->getMorphClass().'-'.$database->getKey());
        $applicationIds = $schedules->map->targetResource()
            ->filter(fn (Model $resource): bool => $resource instanceof Application)
            ->pluck('id')->unique()->values();
        $applications = $applicationIds->isEmpty()
            ? new EloquentCollection
            : Application::query()->whereIn('id', $applicationIds)
                ->whereRelation('environment.project', 'team_id', $teamId)
                ->with(['environment.project', 'destination.server.settings'])
                ->get()
                ->keyBy('id');

        return $schedules->map(function (ScheduledVolumeBackup $schedule) use ($applications, $databasesByKey, $services): ?array {
            $target = $schedule->targetResource();

            if ($target instanceof ServiceApplication || $target instanceof ServiceDatabase) {
                $service = $services->get($target->service_id);

                return $service ? [
                    'schedule' => $schedule,
                    'owner' => $service,
                    'server' => self::serviceServer($service),
                    'environment' => $service->environment,
                    'url' => self::route('project.service.volume-backups.index', $service->environment, ['service_uuid' => $service->uuid]),
                ] : null;
            }

            if ($target instanceof Application) {
                $application = $applications->get($target->id);

                return $application ? [
                    'schedule' => $schedule,
                    'owner' => $application,
                    'server' => $application->destination?->server,
                    'environment' => $application->environment,
                    'url' => self::route('project.application.backup.index', $application->environment, ['application_uuid' => $application->uuid]),
                ] : null;
            }

            $database = $databasesByKey->get($target->getMorphClass().'-'.$target->getKey());

            return $database ? [
                'schedule' => $schedule,
                'owner' => $database,
                'server' => $database->destination?->server,
                'environment' => $database->environment,
                'url' => self::route('project.database.persistent-storage', $database->environment, ['database_uuid' => $database->uuid]),
            ] : null;
        })->filter()->values();
    }

    private static function serviceServer(Service $service): ?Server
    {
        return $service->server ?? $service->destination?->server;
    }

    /**
     * The backups page of a resource. Null when the user cannot see its project.
     *
     * @param  array<string, string>  $parameters
     */
    private static function route(string $name, ?Environment $environment, array $parameters): ?string
    {
        if (! $environment?->project) {
            return null;
        }

        return route($name, ['project_uuid' => $environment->project->uuid, 'environment_uuid' => $environment->uuid, ...$parameters]);
    }

    /**
     * "PostgreSQL" for `standalone-postgresql` and `standalone-supabase/postgres`; the type in words for an engine
     * without a name.
     */
    private static function engineName(string $type): string
    {
        $engine = str($type)->after('standalone-')->afterLast('/')->value();

        return self::ENGINE_NAMES[$engine] ?? str($engine)->headline()->value();
    }
}
