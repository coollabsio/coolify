<?php

namespace App\Actions\VolumeBackup;

use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\Service;
use App\Models\ServiceDatabase;
use Illuminate\Database\Query\Builder;
use Illuminate\Support\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The executions list of the service backups page: the runs of every database and storage schedule of a service, or
 * of a Docker Compose application (which has the same kinds of targets), in one sorted query, and the rows of a page.
 * Livewire Project\Service\BackupExecutions and the Svelte service backups page
 * (Web\Resource\VolumeBackups\ServiceBackupExecutions) use it. The caller authorizes `view` on the resource and
 * passes whether the user may read the output (`viewSensitive`).
 */
class ListServiceBackupExecutions
{
    use AsAction;

    /** The sort keys and their columns. */
    public const SORT_COLUMNS = [
        'target' => 'sort_target',
        'type' => 'sort_type',
        'schedule' => 'sort_schedule',
        'status' => 'status',
        'started' => 'created_at',
        'size' => 'sort_size',
    ];

    /**
     * Whether a sort value such as `started_desc` is valid.
     */
    public static function validSort(string $sortBy): bool
    {
        [$column, $direction] = array_pad(explode('_', $sortBy, 2), 2, null);

        return array_key_exists($column, self::SORT_COLUMNS) && in_array($direction, ['asc', 'desc'], true);
    }

    public function handle(Service|Application $resource, string $sortBy, ?string $uuid = null): Builder
    {
        $databaseScheduleIds = ScheduledDatabaseBackup::query()
            ->where('database_type', (new ServiceDatabase)->getMorphClass())
            ->whereHasMorph('database', [ServiceDatabase::class], fn ($query) => $resource instanceof Service
                ? $query->where('service_id', $resource->id)
                : $query->where('application_id', $resource->id))
            ->select('id');
        $volumeScheduleIds = ScheduledVolumeBackup::query()
            ->when($resource instanceof Service, fn ($query) => $query->forService($resource), fn ($query) => $query->forApplication($resource))
            ->select('id');

        $fileVolumeType = (new LocalFileVolume)->getMorphClass();
        $persistentVolumeType = (new LocalPersistentVolume)->getMorphClass();

        $databaseExecutions = ScheduledDatabaseBackupExecution::query()
            ->select('id', 'uuid', 'created_at', 'status')
            ->selectRaw("'database' as type")
            ->selectRaw("CAST(NULLIF(size, '') AS BIGINT) as sort_size")
            ->selectRaw("(SELECT LOWER(COALESCE(NULLIF(service_databases.human_name, ''), service_databases.name)) FROM scheduled_database_backups JOIN service_databases ON service_databases.id = scheduled_database_backups.database_id WHERE scheduled_database_backups.id = scheduled_database_backup_executions.scheduled_database_backup_id) as sort_target")
            ->selectRaw("'Database' as sort_type")
            ->selectRaw('(SELECT frequency FROM scheduled_database_backups WHERE scheduled_database_backups.id = scheduled_database_backup_executions.scheduled_database_backup_id) as sort_schedule')
            ->whereIn('scheduled_database_backup_id', $databaseScheduleIds)
            ->when($uuid !== null, fn ($query) => $query->where('uuid', $uuid));
        $volumeExecutions = ScheduledVolumeBackupExecution::query()
            ->select('id', 'uuid', 'created_at', 'status')
            ->selectRaw("'storage' as type")
            ->selectRaw('size as sort_size')
            ->selectRaw('(SELECT LOWER(COALESCE((SELECT fs_path FROM local_file_volumes WHERE local_file_volumes.id = scheduled_volume_backups.backupable_id AND scheduled_volume_backups.backupable_type = ?), (SELECT name FROM local_persistent_volumes WHERE local_persistent_volumes.id = scheduled_volume_backups.backupable_id AND scheduled_volume_backups.backupable_type = ?))) FROM scheduled_volume_backups WHERE scheduled_volume_backups.id = scheduled_volume_backup_executions.scheduled_volume_backup_id) as sort_target', [$fileVolumeType, $persistentVolumeType])
            ->selectRaw("(SELECT CASE WHEN backupable_type = ? THEN 'Directory' ELSE 'Volume' END FROM scheduled_volume_backups WHERE scheduled_volume_backups.id = scheduled_volume_backup_executions.scheduled_volume_backup_id) as sort_type", [$fileVolumeType])
            ->selectRaw('(SELECT frequency FROM scheduled_volume_backups WHERE scheduled_volume_backups.id = scheduled_volume_backup_executions.scheduled_volume_backup_id) as sort_schedule')
            ->whereIn('scheduled_volume_backup_id', $volumeScheduleIds)
            ->when($uuid !== null, fn ($query) => $query->where('uuid', $uuid));

        [$sortColumn, $sortDirection] = explode('_', $sortBy, 2);

        return $databaseExecutions->toBase()
            ->unionAll($volumeExecutions->toBase())
            ->orderBy(self::SORT_COLUMNS[$sortColumn], $sortDirection)
            ->orderByDesc('created_at')
            ->orderByDesc('id')
            ->orderBy('type');
    }

    public static function format(Service|Application $resource, Collection $rows, bool $canReadOutput): Collection
    {
        $databaseExecutions = ScheduledDatabaseBackupExecution::query()
            ->with(['scheduledDatabaseBackup.database', 's3Replicas.s3'])
            ->whereIn('id', $rows->where('type', 'database')->pluck('id'))
            ->get()->keyBy('id');
        $volumeExecutions = ScheduledVolumeBackupExecution::query()
            ->with(['scheduledVolumeBackup.backupable.resource', 's3Replicas.s3'])
            ->whereIn('id', $rows->where('type', 'storage')->pluck('id'))
            ->get()->keyBy('id');

        $serviceTeamId = $resource->team()?->id;
        $messageSecrets = null;

        return $rows->map(function (object $row) use ($resource, $databaseExecutions, $volumeExecutions, $serviceTeamId, $canReadOutput, &$messageSecrets): array {
            $isDatabase = $row->type === 'database';
            $execution = $isDatabase ? $databaseExecutions->get($row->id) : $volumeExecutions->get($row->id);
            $schedule = $isDatabase ? $execution->scheduledDatabaseBackup : $execution->scheduledVolumeBackup;
            $s3Storages = $execution->s3Replicas
                ->map(fn ($replica) => $replica->s3?->team_id === $serviceTeamId
                    ? $replica->s3->name.' ('.($replica->s3->isS3() ? 'bucket: '.$replica->s3->bucket : $replica->s3->type->label()).')'
                    : 'Unavailable')
                ->implode(', ');

            return [
                'id' => $row->type.':'.$execution->id,
                'uuid' => $execution->uuid,
                'target' => $isDatabase ? ($schedule->database->human_name ?: $schedule->database->name) : $schedule->targetName(),
                'type' => $isDatabase ? 'Database' : $schedule->targetType(),
                'schedule' => $schedule->frequency,
                's3_tooltip' => $s3Storages === '' ? null : 'S3 storage: '.$s3Storages,
                'status' => $execution->status,
                'started_at' => $execution->created_at,
                'finished_at' => $execution->finished_at ?? $execution->updated_at,
                'size' => $execution->size,
                'message' => match (true) {
                    ! $canReadOutput => null,
                    $isDatabase => $execution->redactedMessage($messageSecrets ??= ScheduledDatabaseBackupExecution::messageRedactionSecretsFor($resource)),
                    default => $execution->message,
                },
                'filename' => $execution->filename,
                'download_url' => $execution->status === 'success' && $execution->isDownloadable()
                    ? route($isDatabase ? 'download.backup' : 'download.volume-backup', $execution->id)
                    : null,
            ];
        });
    }
}
