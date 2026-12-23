<?php

namespace App\Http\Controllers\Web\Resource\VolumeBackups;

use App\Actions\VolumeBackup\SaveVolumeBackupSchedule;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\Server;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Collection;

/**
 * The props of the Svelte storage backup pages, in the shape of the Blade views they replace:
 * livewire/project/{application/backup,service/volume-backup}/index.blade.php (the schedule rows) and
 * livewire/project/shared/storages/volume-backups{,/*}.blade.php (the settings and the executions of a schedule).
 */
final class VolumeBackupRows
{
    public const EXECUTIONS_PER_PAGE = 10;

    /**
     * One row of the schedule table of the backups index (a volume or directory schedule).
     *
     * @param  int|null  $teamId  only the S3 storages of this team count (service page); null keeps all
     * @return array<string, mixed>
     */
    public static function scheduleRow(ScheduledVolumeBackup $backup, ?int $teamId = null): array
    {
        $latest = $backup->latestExecution;
        $s3s = ($backup->s3Storages->isNotEmpty() ? $backup->s3Storages : collect([$backup->s3])->filter())
            ->when($teamId !== null, fn (Collection $storages) => $storages->where('team_id', $teamId));

        return [
            'key' => 'storage:'.$backup->id,
            'uuid' => $backup->uuid,
            'kind' => 'storage',
            'name' => $backup->targetName(),
            'type' => $backup->targetType(),
            'frequency' => $backup->frequency,
            'enabled' => (bool) $backup->enabled,
            ...self::latestStatus($latest?->status, (bool) $backup->enabled, $latest?->finished_at),
            'saveS3' => (bool) $backup->save_s3,
            's3Names' => $s3s->pluck('name')->values()->all(),
            's3Tooltip' => self::s3Tooltip((bool) $backup->save_s3, $s3s, $teamId !== null),
            'executions' => (int) $backup->executions_count,
            'canBackup' => true,
            'backupTitle' => null,
        ];
    }

    /**
     * One row of a service database schedule (livewire/project/service/volume-backup/index.blade.php).
     *
     * @return array<string, mixed>
     */
    public static function databaseScheduleRow(ScheduledDatabaseBackup $backup, ?int $teamId): array
    {
        $latest = $backup->latest_log;
        $s3s = ($backup->s3Storages->isNotEmpty() ? $backup->s3Storages : collect([$backup->s3])->filter())->where('team_id', $teamId);
        $running = str($backup->database->status)->startsWith('running');

        return [
            'key' => 'database:'.$backup->id,
            'uuid' => $backup->uuid,
            'kind' => 'database',
            'name' => $backup->database->human_name ?: $backup->database->name,
            'removedFromCompose' => (bool) $backup->database->is_removed_from_compose,
            'type' => 'Database',
            'frequency' => $backup->frequency,
            'enabled' => (bool) $backup->enabled,
            ...self::latestStatus($latest?->status, (bool) $backup->enabled, $latest?->finished_at),
            'saveS3' => (bool) $backup->save_s3,
            's3Names' => $s3s->pluck('name')->values()->all(),
            's3Tooltip' => self::s3Tooltip((bool) $backup->save_s3, $s3s, true),
            'executions' => (int) $backup->executions_count,
            'canBackup' => $running,
            'backupTitle' => $running ? null : 'The database must be running to start a backup.',
        ];
    }

    /**
     * The settings of a schedule (VolumeBackups::mount()), in the keys of SaveVolumeBackupSchedule::RULES.
     *
     * @return array<string, mixed>
     */
    public static function settings(LocalPersistentVolume|LocalFileVolume $storage, Model $resource, ?ScheduledVolumeBackup $backup): array
    {
        $available = SaveVolumeBackupSchedule::selectableS3Storages($storage, $resource)->orderBy('name')->get();
        $server = $backup?->server() ?? data_get($resource, 'destination.server');
        $selectedIds = $backup?->selectedS3Storages()->pluck('id') ?? collect();

        return [
            'uuid' => $backup?->uuid,
            'targetType' => $backup?->targetType() ?? ($storage instanceof LocalFileVolume ? 'Directory' : 'Volume'),
            'targetName' => $backup?->targetName() ?? ($storage instanceof LocalFileVolume ? $storage->fs_path : $storage->name),
            'timezone' => data_get($server, 'settings.server_timezone', 'Instance timezone'),
            's3Storages' => $available->map(fn ($s3): array => [
                'value' => $s3->id,
                'label' => $s3->name.($s3->is_usable ? '' : ' (unavailable)'),
            ])->values()->all(),
            'fields' => [
                'frequency' => $backup->frequency ?? 'daily',
                'enabled' => (bool) ($backup->enabled ?? false),
                'saveToS3' => (bool) ($backup->save_s3 ?? false),
                'disableLocalBackup' => (bool) ($backup->disable_local_backup ?? false),
                'stopDuringBackup' => (bool) ($backup->stop_during_backup ?? false),
                's3StorageIds' => ($selectedIds->isNotEmpty() ? $selectedIds : $available->take(1)->pluck('id'))->values()->all(),
                'retentionAmountLocally' => $backup->retention_amount_locally ?? 7,
                'retentionDaysLocally' => $backup->retention_days_locally ?? 0,
                'retentionMaxStorageLocally' => $backup->retention_max_storage_locally ?? 0,
                'retentionAmountS3' => $backup->retention_amount_s3 ?? 7,
                'retentionDaysS3' => $backup->retention_days_s3 ?? 0,
                'retentionMaxStorageS3' => $backup->retention_max_storage_s3 ?? 0,
                'timeout' => $backup->timeout ?? ScheduledVolumeBackup::DEFAULT_TIMEOUT,
                'missingBackupNotificationDays' => $backup->missing_backup_notification_days ?? 0,
            ],
        ];
    }

    /**
     * One page of the executions of a schedule (the paginator of VolumeBackups::render()).
     *
     * @return array{total: int, page: int, lastPage: int, perPage: int, from: int, to: int, executions: list<array<string, mixed>>}
     */
    public static function executionsPage(ScheduledVolumeBackup $backup, int $page, int $perPage, bool $canReadOutput): array
    {
        $perPage = max(1, min(100, $perPage));
        $paginator = $backup->executions()->with('s3Replicas.s3')->paginate($perPage, page: max(1, $page));
        $server = $backup->server();

        return [
            'total' => $paginator->total(),
            'page' => $paginator->currentPage(),
            'lastPage' => $paginator->lastPage(),
            'perPage' => $perPage,
            'from' => $paginator->firstItem() ?? 0,
            'to' => $paginator->lastItem() ?? 0,
            'executions' => collect($paginator->items())
                ->map(fn (ScheduledVolumeBackupExecution $execution): array => self::executionRow($execution, $server, $canReadOutput))
                ->values()
                ->all(),
        ];
    }

    /**
     * One row of livewire/project/shared/storages/volume-backups/executions.blade.php.
     *
     * @return array<string, mixed>
     */
    public static function executionRow(ScheduledVolumeBackupExecution $execution, ?Server $server, bool $canReadOutput): array
    {
        $running = $execution->status === 'running';
        $finishedAt = $execution->finished_at ?? $execution->updated_at;
        $replicas = $execution->s3Replicas;
        $hasLiveS3Copies = $replicas->isNotEmpty()
            ? $replicas->contains(fn ($replica) => $replica->s3_uploaded === true && ! $replica->s3_storage_deleted)
            : $execution->s3_uploaded === true && ! $execution->s3_storage_deleted;
        $recoveryPending = ! $running && $execution->hasPendingRecovery();
        $recoveryErrorLabel = match ($execution->recovery_error) {
            's3_auth' => 'S3 credentials',
            's3_bucket' => 'S3 bucket missing',
            'server_unreachable' => 'server unreachable',
            'remote_command' => 'remote command failed',
            default => 'unknown error',
        };
        $started = formatDateInServerTimezone($execution->created_at, $server);

        return [
            'id' => $execution->id,
            'status' => $execution->status,
            'statusLabel' => match (true) {
                $running => 'In progress',
                $execution->status === 'success' && $execution->s3_uploaded === false => 'S3 warning',
                default => str($execution->status)->headline()->toString(),
            },
            'statusType' => match ($execution->status) {
                'running' => 'warning',
                'success' => $execution->s3_uploaded === false ? 'warning' : 'success',
                'failed' => 'error',
                default => 'neutral',
            },
            'filename' => $execution->filename,
            'title' => 'Started: '.$started.($running ? '' : "\nEnded: ".formatDateInServerTimezone($finishedAt, $server)),
            'runningFor' => $running ? calculateDuration($execution->created_at, now()) : null,
            'finishedAt' => $running ? null : formatDateInServerTimezone($finishedAt, $server),
            'finishedAgo' => $running ? null : $finishedAt->diffForHumans(),
            'duration' => $running ? null : calculateDuration($execution->created_at, $finishedAt),
            'size' => $execution->size > 0 ? formatBytes($execution->size) : '-',
            'localDeleted' => (bool) $execution->local_storage_deleted,
            'replicas' => $replicas->map(fn ($replica): array => [
                'id' => $replica->id,
                'label' => $replica->s3?->name ?? 'Removed S3 storage',
                'status' => $replica->s3_storage_deleted
                    ? 'deleted'
                    : match ($replica->s3_uploaded) {
                        true => null,
                        false => 'failed',
                        default => $running ? 'pending' : 'not uploaded',
                    },
                'type' => $replica->s3_storage_deleted || $replica->s3_uploaded === null
                    ? 'neutral'
                    : ($replica->s3_uploaded ? 'success' : 'error'),
                'title' => $canReadOutput ? $replica->message : null,
            ])->values()->all(),
            'legacyS3' => $replicas->isEmpty() && $execution->s3_uploaded !== null ? [
                'status' => $execution->s3_storage_deleted ? 'S3 deleted' : ($execution->s3_uploaded ? 'S3' : 'S3 failed'),
                'type' => $execution->s3_storage_deleted ? 'neutral' : ($execution->s3_uploaded ? 'success' : 'error'),
            ] : null,
            'recoveryPending' => $recoveryPending,
            'recoveryNeedsAttention' => (bool) $execution->recovery_needs_attention,
            'recoveryErrorLabel' => $recoveryErrorLabel,
            'recoveryTitle' => $execution->recovery_error ? 'Last attempt: '.$recoveryErrorLabel : null,
            'downloadable' => $execution->status === 'success' && $execution->isDownloadable(),
            'deleteActions' => $execution->local_storage_deleted
                ? ['This backup execution record will be deleted.']
                : ['This backup will be permanently deleted from local storage.'],
            'deleteCheckboxes' => $hasLiveS3Copies
                ? [['id' => 'delete_backup_s3', 'label' => 'Delete the selected backup permanently from every S3 storage']]
                : [],
            'message' => $execution->message && $canReadOutput ? $execution->message : null,
        ];
    }

    /**
     * The status column of a schedule row (the latest execution, else Waiting or Disabled).
     *
     * @return array{status: string, statusLabel: string, statusType: string, lastRunAt: int, lastRun: string}
     */
    private static function latestStatus(?string $status, bool $enabled, $finishedAt): array
    {
        // A disabled schedule shows "Disabled" unless a run is in progress (not the result of its last run).
        if (! $enabled && $status !== 'running') {
            $status = null;
        }

        return [
            'status' => match ($status) {
                'running' => 'in progress',
                'success' => 'success',
                'failed' => 'failed',
                default => $enabled ? 'waiting' : 'disabled',
            },
            'statusLabel' => match ($status) {
                'running' => 'In progress',
                'success' => 'Success',
                'failed' => 'Failed',
                default => $enabled ? 'Waiting' : 'Disabled',
            },
            'statusType' => match ($status) {
                'running' => 'warning',
                'success' => 'success',
                'failed' => 'error',
                default => 'neutral',
            },
            'lastRunAt' => $finishedAt?->timestamp ?? ($status === 'running' ? now()->timestamp : 0),
            'lastRun' => $finishedAt?->diffForHumans() ?? ($status === 'running' ? 'Running now' : 'Never'),
        ];
    }

    /**
     * The tooltip of the S3 column. The service page names the bucket or the type of each storage.
     */
    private static function s3Tooltip(bool $saveS3, Collection $storages, bool $withBucket): string
    {
        if (! $saveS3) {
            return 'S3 storage: Not configured';
        }
        if ($storages->isEmpty()) {
            return 'S3 storage: Unavailable';
        }

        return 'S3 storage: '.($withBucket
            ? $storages->map(fn ($s3) => $s3->name.' ('.($s3->isS3() ? 'bucket: '.$s3->bucket : $s3->type->label()).')')->join(', ')
            : $storages->pluck('name')->join(', '));
    }
}
