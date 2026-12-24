<?php

namespace App\Support;

use App\Actions\Node\DumpNodeDatabase;
use App\Actions\Node\ManageNodeDatabaseBackups;
use App\Actions\Node\ManageNodeVolumeBackups;
use App\Actions\Node\RestoreNodeDatabase;
use App\Actions\Shared\DeleteScheduledVolumeBackup;
use App\Models\NodeVolume;
use App\Models\NodeWorkload;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledVolumeBackup;
use App\Models\User;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Support\Collection;
use Illuminate\Validation\ValidationException;
use RuntimeException;
use Throwable;

/**
 * The Backups page of a cluster application or database, for both UIs: Livewire
 * Project\ClusterApplication\{DatabaseBackups,VolumeBackups} and Sections\ClusterBackupsSection (Svelte). The field names are
 * the names of the forms; ManageNodeDatabaseBackups and ManageNodeVolumeBackups do the work. The caller authorizes `update` or
 * `delete` on the workload and checks the password. Schedules and S3 storages are looked up in the scope of the workload.
 */
final class ClusterBackups
{
    public const int PER_PAGE = 10;

    public const array DATABASE_MESSAGES = ['databasesToBackup.regex' => 'Enter database names separated by commas. A name has letters, digits, `_`, and `-`.'];

    /** The fields that the schedule pages of both kinds have. */
    private const array SHARED_RULES = [
        'frequency' => ['required', 'string'],
        's3StorageId' => ['required', 'integer'],
        'retentionAmountS3' => ['required', 'integer', 'min:0', 'max:10000'],
        'retentionDaysS3' => ['required', 'integer', 'min:0'],
        'retentionMaxStorageS3' => ['required', 'numeric', 'min:0'],
        'timeout' => ['required', 'integer', 'min:60', 'max:36000'],
        'missingBackupNotificationDays' => ['required', 'integer', 'min:0', 'max:365'],
    ];

    /** @return array<string, list<string>> */
    public static function databaseRules(): array
    {
        return [
            ...self::SHARED_RULES,
            'databasesToBackup' => ManageNodeDatabaseBackups::scheduleRules()['databases_to_backup'],
            'dumpAll' => ['required', 'boolean'],
        ];
    }

    /** @return array<string, list<string>> */
    public static function volumeRules(): array
    {
        return [...self::SHARED_RULES, 'stopDuringBackup' => ['required', 'boolean']];
    }

    /** @return array{frequency: string, databasesToBackup: string, dumpAll: bool, s3StorageId: string, retentionAmountS3: int, retentionDaysS3: int, retentionMaxStorageS3: float, timeout: int, missingBackupNotificationDays: int} */
    public static function databaseForm(ScheduledDatabaseBackup $backup): array
    {
        return [
            'frequency' => $backup->frequency,
            'databasesToBackup' => (string) $backup->databases_to_backup,
            'dumpAll' => (bool) $backup->dump_all,
            's3StorageId' => (string) ($backup->s3_storage_id ?? ''),
            'retentionAmountS3' => (int) $backup->database_backup_retention_amount_s3,
            'retentionDaysS3' => (int) $backup->database_backup_retention_days_s3,
            'retentionMaxStorageS3' => (float) $backup->database_backup_retention_max_storage_s3,
            'timeout' => (int) ($backup->timeout ?? 3600),
            'missingBackupNotificationDays' => (int) $backup->missing_backup_notification_days,
        ];
    }

    /** @return array{frequency: string, stopDuringBackup: bool, s3StorageId: string, retentionAmountS3: int, retentionDaysS3: int, retentionMaxStorageS3: float, timeout: int, missingBackupNotificationDays: int} */
    public static function volumeForm(ScheduledVolumeBackup $backup): array
    {
        return [
            'frequency' => $backup->frequency,
            'stopDuringBackup' => $backup->stop_during_backup,
            's3StorageId' => (string) ($backup->s3_storage_id ?? ''),
            'retentionAmountS3' => $backup->retention_amount_s3,
            'retentionDaysS3' => $backup->retention_days_s3,
            'retentionMaxStorageS3' => (float) $backup->retention_max_storage_s3,
            'timeout' => $backup->timeout,
            'missingBackupNotificationDays' => $backup->missing_backup_notification_days,
        ];
    }

    /**
     * @throws ValidationException `newFrequency` or `newS3StorageId`.
     * @throws RuntimeException The database cannot have dump backups, or Nodes are off.
     */
    public static function createDatabaseSchedule(NodeWorkload $workload, string $frequency, int $s3StorageId, User $user): ScheduledDatabaseBackup
    {
        return self::withFormFields(
            ['frequency' => 'newFrequency', 's3_storage' => 'newS3StorageId'],
            fn (): ScheduledDatabaseBackup => ManageNodeDatabaseBackups::make()->createSchedule($workload, $frequency, self::storage($workload, $s3StorageId), $user),
        );
    }

    /**
     * @throws ValidationException `newVolumeUuid`, `newFrequency`, or `newS3StorageId`.
     * @throws RuntimeException Nodes are off.
     */
    public static function createVolumeSchedule(NodeWorkload $workload, string $volumeUuid, string $frequency, int $s3StorageId, User $user): ScheduledVolumeBackup
    {
        return self::withFormFields(
            ['frequency' => 'newFrequency', 'volume' => 'newVolumeUuid', 's3_storage' => 'newS3StorageId'],
            fn (): ScheduledVolumeBackup => ManageNodeVolumeBackups::make()->createSchedule(
                $workload,
                ManageNodeVolumeBackups::volumesOf($workload)->firstWhere('uuid', $volumeUuid),
                $frequency,
                self::storage($workload, $s3StorageId),
                $user,
            ),
        );
    }

    /**
     * @param  array<string, mixed>  $form  The validated fields of databaseRules().
     *
     * @throws ValidationException With the names of the form fields.
     */
    public static function saveDatabaseSchedule(NodeWorkload $workload, ScheduledDatabaseBackup $backup, array $form, User $user): void
    {
        self::withFormFields(['s3_storage' => 's3StorageId'], fn () => ManageNodeDatabaseBackups::make()->updateSchedule($workload, $backup, [
            'frequency' => $form['frequency'],
            'databases_to_backup' => $form['databasesToBackup'] ?? '',
            'dump_all' => $form['dumpAll'],
            's3_storage' => self::storage($workload, (int) $form['s3StorageId'], $backup->s3_storage_id),
            'database_backup_retention_amount_s3' => $form['retentionAmountS3'],
            'database_backup_retention_days_s3' => $form['retentionDaysS3'],
            'database_backup_retention_max_storage_s3' => $form['retentionMaxStorageS3'],
            'timeout' => $form['timeout'],
            'missing_backup_notification_days' => $form['missingBackupNotificationDays'],
        ], $user));
    }

    /**
     * @param  array<string, mixed>  $form  The validated fields of volumeRules().
     *
     * @throws ValidationException With the names of the form fields.
     */
    public static function saveVolumeSchedule(NodeWorkload $workload, ScheduledVolumeBackup $backup, array $form, User $user): void
    {
        self::withFormFields(['stop_during_backup' => 'stopDuringBackup', 's3_storage' => 's3StorageId'], fn () => ManageNodeVolumeBackups::make()->updateSchedule($workload, $backup, [
            'frequency' => $form['frequency'],
            'stop_during_backup' => $form['stopDuringBackup'],
            's3_storage' => self::storage($workload, (int) $form['s3StorageId'], $backup->s3_storage_id),
            'retention_amount_s3' => $form['retentionAmountS3'],
            'retention_days_s3' => $form['retentionDaysS3'],
            'retention_max_storage_s3' => $form['retentionMaxStorageS3'],
            'timeout' => $form['timeout'],
            'missing_backup_notification_days' => $form['missingBackupNotificationDays'],
        ], $user));
    }

    /** Queues the restore of a dump of this schedule into the running database. */
    public static function restore(NodeWorkload $workload, ScheduledDatabaseBackup $backup, int $executionId, User $user): void
    {
        $execution = $backup->executions()->whereKey($executionId)->firstOrFail();
        RestoreNodeDatabase::queue($workload, $execution, $user);
        auditLog('ui.database.backup_restore_started', [
            'team_id' => $workload->team_id,
            'database_uuid' => $workload->uuid,
            'backup_uuid' => $backup->uuid,
            'execution_uuid' => $execution->uuid,
        ]);
    }

    /**
     * Deletes one finished execution, and its copies in S3 when the user selected them.
     *
     * @param  array<mixed>  $selectedActions
     *
     * @throws RuntimeException With the message for the user.
     */
    public static function deleteExecution(ScheduledDatabaseBackup|ScheduledVolumeBackup $backup, int $executionId, array $selectedActions): void
    {
        $execution = $backup->executions()->whereKey($executionId)->first();
        if ($execution === null || $execution->status === 'running') {
            throw new RuntimeException('Wait for the backup to finish before deleting it.');
        }
        try {
            if (in_array('delete_backup_s3', $selectedActions, true)) {
                $execution->deleteS3Copies();
            }
            $execution->delete();
        } catch (Throwable $exception) {
            throw new RuntimeException('Failed to delete backup: '.$exception->getMessage(), previous: $exception);
        }
    }

    /**
     * @param  array<mixed>  $selectedActions
     *
     * @throws RuntimeException With the message for the user.
     */
    public static function deleteSchedule(NodeWorkload $workload, ScheduledDatabaseBackup|ScheduledVolumeBackup $backup, array $selectedActions): void
    {
        $deleteS3 = in_array('delete_associated_backups_s3', $selectedActions, true);
        try {
            $backup instanceof ScheduledDatabaseBackup
                ? ManageNodeDatabaseBackups::make()->deleteSchedule($workload, $backup, $deleteS3)
                : DeleteScheduledVolumeBackup::run($backup, deleteLocalArchives: false, deleteS3Archives: $deleteS3);
        } catch (Throwable $exception) {
            throw new RuntimeException('Could not delete the backup schedule: '.$exception->getMessage(), previous: $exception);
        }
    }

    /** @return list<array{value: string, label: string}> Usable S3 storages of the team of the workload, plus the current one. */
    public static function s3Options(NodeWorkload $workload, ?int $currentId = null): array
    {
        return ManageNodeVolumeBackups::storages($workload, $currentId)->orderBy('name')->get()
            ->map(fn (S3Storage $s3): array => ['value' => (string) $s3->id, 'label' => $s3->name.($s3->is_usable ? '' : ' (unavailable)')])
            ->all();
    }

    /** The S3 storage that the "New scheduled backup" dialog selects first. */
    public static function defaultStorageId(NodeWorkload $workload): string
    {
        return (string) (ManageNodeVolumeBackups::storages($workload)->first()?->id ?? '');
    }

    /**
     * The volumes without a schedule.
     *
     * @param  Collection<int, NodeVolume>  $volumes
     * @param  Collection<int, ScheduledVolumeBackup>  $schedules
     * @return list<array{value: string, label: string}>
     */
    public static function newVolumeOptions(Collection $volumes, Collection $schedules): array
    {
        return $volumes
            ->reject(fn (NodeVolume $volume): bool => $schedules->contains('backupable_id', $volume->id))
            ->map(fn (NodeVolume $volume): array => ['value' => $volume->uuid, 'label' => "{$volume->name} ({$volume->mount_path})".($volume->isStackVolume() ? ', shared' : '')])
            ->values()->all();
    }

    public static function nodeSupportsDumps(NodeWorkload $workload): bool
    {
        $node = $workload->nodes()->orderBy('nodes.id')->first();

        return $node !== null && collect(DumpNodeDatabase::CAPABILITIES)->every(fn (string $capability): bool => $node->supportsCapability($capability) === true);
    }

    /** Cluster backups use the timezone of the instance. */
    public static function timezone(): string
    {
        return instanceSettings()->instance_timezone ?: config('app.timezone');
    }

    /** @return Builder<ScheduledDatabaseBackup> The schedules with what the list shows. */
    public static function databaseSchedules(NodeWorkload $workload): Builder
    {
        return ManageNodeDatabaseBackups::schedulesOf($workload)->with(['latest_log', 's3'])->withCount('executions')->latest();
    }

    /** @return Builder<ScheduledVolumeBackup> The schedules with what the list shows. */
    public static function volumeSchedules(NodeWorkload $workload): Builder
    {
        return ManageNodeVolumeBackups::schedulesOf($workload)->with(['backupable.node', 'latestExecution', 's3'])->withCount('executions')->latest();
    }

    /** The storage with this ID in the team of the workload, or null. */
    private static function storage(NodeWorkload $workload, int $id, ?int $currentId = null): ?S3Storage
    {
        return ManageNodeVolumeBackups::storages($workload, $currentId)->whereKey($id)->first();
    }

    /**
     * Renames the fields of a validation error to the fields of the form.
     *
     * @template T
     *
     * @param  array<string, string>  $fields
     * @param  callable(): T  $callback
     * @return T
     */
    private static function withFormFields(array $fields, callable $callback): mixed
    {
        try {
            return $callback();
        } catch (ValidationException $exception) {
            throw ValidationException::withMessages(collect($exception->errors())
                ->mapWithKeys(fn (array $messages, string $key): array => [$fields[$key] ?? $key => $messages[0]])
                ->all());
        }
    }
}
