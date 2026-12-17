<?php

namespace App\Support;

use App\Actions\Database\SaveDatabaseBackupSchedule;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Services\FileDownloadStorageService;
use Illuminate\Http\Request;

/**
 * The schedule form of Livewire\Project\Database\BackupEdit for the Svelte pages that show it
 * (components/settings/backup/BackupSchedule.svelte): the props of the form and the submitted form.
 * Used by Web\Settings\BackupController and Web\Database\DatabaseBackupsController.
 */
final class DatabaseBackupScheduleForm
{
    /**
     * The schedule form fields (BackupEdit::syncData()), in the field names of the form.
     *
     * @return array<string, mixed>
     */
    public static function props(ScheduledDatabaseBackup $backup): array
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
    public static function input(Request $request): array
    {
        $fields = array_keys(SaveDatabaseBackupSchedule::rules());
        $input = collect($request->only($fields))->all();
        $input['s3_storage_ids'] = is_array($request->input('s3_storage_ids')) ? array_values($request->input('s3_storage_ids')) : [];
        foreach (['enabled', 'save_s3', 'disable_local_backup', 'dump_all'] as $key) {
            $input[$key] = filter_var($request->input($key), FILTER_VALIDATE_BOOLEAN, FILTER_NULL_ON_FAILURE);
        }

        return $input;
    }
}
