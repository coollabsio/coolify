<?php

namespace App\Actions\ResourceStorage;

use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\ScheduledVolumeBackup;
use App\Models\ServiceDatabase;
use App\Traits\AuditsStorageChanges;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The file and directory mounts of Livewire Project\Service\FileStorage and of the Svelte persistent storage section
 * (Sections\PersistentStorageSection): what a mount shows (describe()) and the changes to it. The callers authorize
 * (`update`, or `delete` with the password confirmation for remove()) and validate; each method throws or returns
 * the error message of the Livewire toast.
 */
class FileStorageMount
{
    use AsAction;
    use AuditsStorageChanges;

    public const DETACHED_EDIT_MESSAGE = 'This storage is not in the Docker Compose file anymore and cannot be edited.';

    public const CHANGED_ELSEWHERE_MESSAGE = 'This file mount changed somewhere else. Coolify loaded the saved version. Make your change again.';

    public const DETACHED_CHANGE_MESSAGE = 'This storage is not in the Docker Compose file anymore. Coolify does not change its files on the server.';

    /**
     * The mount, with the backup badge and the texts of the delete confirmation.
     *
     * @return array{hasEnabledBackup: bool, backupUrl: ?string, deletionActions: list<string>, deletionCheckboxes: list<array{id: string, label: string}>, isYamlFile: bool}
     */
    public function handle(Model $resource, LocalFileVolume $fileStorage): array
    {
        return [
            ...$this->backupStatus($resource, $fileStorage),
            ...$this->deletionTexts($fileStorage),
            'isYamlFile' => str($fileStorage->fs_path)->lower()->endsWith(['.yml', '.yaml']),
        ];
    }

    /**
     * @return array{hasEnabledBackup: bool, backupUrl: ?string}
     */
    public function backupStatus(Model $resource, LocalFileVolume $fileStorage): array
    {
        $backup = $fileStorage->is_directory
            ? $fileStorage->scheduledBackups()->first()
            : null;

        if (! ($backup?->enabled ?? false)) {
            return ['hasEnabledBackup' => false, 'backupUrl' => null];
        }

        if ($resource instanceof ServiceDatabase) {
            return ['hasEnabledBackup' => true, 'backupUrl' => route('project.service.database.backups', [
                'project_uuid' => $resource->service->project()->uuid,
                'environment_uuid' => $resource->service->environment->uuid,
                'service_uuid' => $resource->service->uuid,
                'stack_service_uuid' => $resource->uuid,
            ])];
        }

        if (! $resource instanceof Application) {
            return ['hasEnabledBackup' => false, 'backupUrl' => null];
        }

        $parameters = [
            'project_uuid' => $resource->project()->uuid,
            'environment_uuid' => $resource->environment->uuid,
            'application_uuid' => $resource->uuid,
        ];
        $hasOtherBackups = ScheduledVolumeBackup::query()
            ->forApplication($resource)
            ->where('id', '!=', $backup->id)
            ->exists();

        return ['hasEnabledBackup' => true, 'backupUrl' => $hasOtherBackups
            ? route('project.application.backup.index', [...$parameters, 'search' => $fileStorage->fs_path])
            : route('project.application.backup.show', [...$parameters, 'backup_uuid' => $backup->uuid])];
    }

    /**
     * @return array{deletionActions: list<string>, deletionCheckboxes: list<array{id: string, label: string}>}
     */
    public function deletionTexts(LocalFileVolume $fileStorage): array
    {
        $kind = $fileStorage->is_directory ? 'directory' : 'file';
        $deletionActions = match (true) {
            $fileStorage->is_detached_from_compose => [],
            $fileStorage->is_host_file => ['The mount will be removed from the container.'],
            default => ["The selected {$kind} will be permanently deleted from the container."],
        };
        $deletionCheckboxes = [];

        if (self::canDeleteFromServer($fileStorage)) {
            $deletionCheckboxes[] = [
                'id' => 'permanently_delete',
                'label' => $fileStorage->is_directory
                    ? 'The selected directory and all its contents will be permanently deleted from the server.'
                    : 'The selected file will be permanently deleted from the server.',
            ];
        } else {
            $deletionActions[] = "Only the mount configuration will be removed. The {$kind} at {$fileStorage->fs_path} is not deleted on the server.";
        }

        return ['deletionActions' => $deletionActions, 'deletionCheckboxes' => $deletionCheckboxes];
    }

    /**
     * Only mounts inside the resource directory are ever deleted on the server, and never a mount that is not in the
     * Docker Compose file anymore.
     */
    public static function canDeleteFromServer(LocalFileVolume $fileStorage): bool
    {
        return ! $fileStorage->is_detached_from_compose
            && ! $fileStorage->is_host_file
            && ! $fileStorage->isOutsideResourceDirectory();
    }

    /**
     * Version of the saved fields that a form shows. A form that keeps it can stop a save when the record changed
     * after the load (Livewire FileStorage::reloadIfChangedElsewhere()).
     */
    public static function savedVersion(LocalFileVolume $fileStorage): string
    {
        return hash('xxh128', json_encode([
            $fileStorage->content,
            (bool) $fileStorage->is_based_on_git,
            (bool) $fileStorage->is_preview_suffix_enabled,
        ]));
    }

    /**
     * Livewire FileStorage::submit(): saves the content and writes the file on the server. On a failure, the saved
     * values are restored and the error is thrown.
     *
     * @return string|null The error message, or null when saved.
     */
    public function save(Model $resource, LocalFileVolume $fileStorage, ?string $content, bool $isBasedOnGit, bool $isPreviewSuffixEnabled): ?string
    {
        if ($fileStorage->is_detached_from_compose) {
            return self::DETACHED_EDIT_MESSAGE;
        }

        if ($error = self::editBlockedReason($fileStorage)) {
            return $error;
        }

        $original = $fileStorage->getRawOriginal();
        try {
            if ($fileStorage->is_directory) {
                $content = null;
            }
            $fileStorage->content = $content;
            $fileStorage->is_based_on_git = $isBasedOnGit;
            $fileStorage->is_preview_suffix_enabled = $isPreviewSuffixEnabled;
            $changedFields = auditChangedFields($fileStorage);
            $fileStorage->save();
            $fileStorage->saveStorageOnServer();
            $this->auditUpdate($resource, $fileStorage, $changedFields);
        } catch (\Throwable $e) {
            $fileStorage->setRawAttributes($original);
            $fileStorage->save();

            throw $e;
        }

        return null;
    }

    /**
     * Why the fields of the mount cannot be edited, or null when they can. The REST API uses the same rule for content.
     */
    public static function editBlockedReason(LocalFileVolume $fileStorage): ?string
    {
        if ($fileStorage->is_host_file) {
            return 'Host file mounts are bind-only and cannot be edited.';
        }

        if ($fileStorage->is_too_large) {
            return 'File on server is too large to edit.';
        }

        return null;
    }

    /**
     * Livewire FileStorage::instantSave(): saves the settings (and the content) without writing on the server.
     *
     * @return string|null The error message, or null when saved.
     */
    public function saveSettings(Model $resource, LocalFileVolume $fileStorage, ?string $content, bool $isBasedOnGit, bool $isPreviewSuffixEnabled): ?string
    {
        if ($error = self::editBlockedReason($fileStorage)) {
            return $error;
        }

        $fileStorage->content = $content;
        $fileStorage->is_based_on_git = $isBasedOnGit;
        $fileStorage->is_preview_suffix_enabled = $isPreviewSuffixEnabled;

        $changedFields = auditChangedFields($fileStorage);
        $fileStorage->save();
        $this->auditUpdate($resource, $fileStorage, $changedFields);

        return null;
    }

    /**
     * Livewire FileStorage::useVariablePath(): switches a storage that kept its host path to its new Compose source.
     * The next deployment mounts the path that Docker Compose resolves and writes the storage there; the data at the
     * old path stays where it is. On a failure, the model is refreshed and the error is thrown.
     *
     * @return string|null The error message, or null when switched.
     */
    public function useVariablePath(Model $resource, LocalFileVolume $fileStorage): ?string
    {
        if ($fileStorage->is_detached_from_compose) {
            return self::DETACHED_CHANGE_MESSAGE;
        }

        $variablePath = $fileStorage->variable_fs_path;
        if (blank($variablePath)) {
            return 'This storage already uses its Compose source.';
        }

        try {
            $fileStorage->fs_path = $variablePath;
            $fileStorage->variable_fs_path = null;
            $fileStorage->pending_initialization = true;
            $changedFields = auditChangedFields($fileStorage);
            $fileStorage->save();
            $this->auditUpdate($resource, $fileStorage, $changedFields, 'switched_to_variable_path');
        } catch (\Throwable $e) {
            $fileStorage->refresh();

            throw $e;
        }

        return null;
    }

    /**
     * Livewire FileStorage::convertToDirectory() / convertToFile(). On a failure, the model is refreshed and the error
     * is thrown.
     */
    public function convert(Model $resource, LocalFileVolume $fileStorage, bool $toDirectory): void
    {
        try {
            if ($fileStorage->is_detached_from_compose) {
                throw new \RuntimeException(self::DETACHED_CHANGE_MESSAGE);
            }

            if ($fileStorage->shouldBeReadOnlyInUI()) {
                throw new \RuntimeException('Read-only storage cannot be converted. Its files stay on the server.');
            }

            if (! $toDirectory && $fileStorage->scheduledBackups()->exists()) {
                throw new \RuntimeException('Delete this directory backup schedule and its archives before converting it to a file.');
            }

            if ($fileStorage->is_host_file) {
                throw new \Exception('Host file mounts are bind-only and cannot be converted.');
            }

            $fileStorage->deleteStorageOnServer();
            $fileStorage->is_directory = $toDirectory;
            $fileStorage->content = null;
            if ($toDirectory) {
                $fileStorage->is_based_on_git = false;
            } elseif (data_get($resource, 'settings.is_preserve_repository_enabled')) {
                $fileStorage->is_based_on_git = true;
            }
            $changedFields = auditChangedFields($fileStorage);
            $fileStorage->saveStorageOnServer();
            $fileStorage->save();
            $this->auditUpdate($resource, $fileStorage, $changedFields, $toDirectory ? 'converted_to_directory' : 'converted_to_file');
        } catch (\Throwable $e) {
            $fileStorage->refresh();

            throw $e;
        }
    }

    /**
     * Livewire FileStorage::loadStorageOnServer(): reads the file from the server.
     */
    public function loadFromServer(LocalFileVolume $fileStorage): void
    {
        if ($fileStorage->is_host_file) {
            throw new \Exception('Host file mounts are bind-only and cannot be loaded from the server.');
        }

        $fileStorage->loadStorageOnServer();
    }

    /**
     * Livewire FileStorage::delete(), after the password confirmation.
     *
     * @param  list<string>  $selectedActions  The checked checkboxes of the confirmation (`permanently_delete`).
     * @return string|null The message of the success toast, or null when the mount has backups.
     */
    public function remove(Model $resource, LocalFileVolume $fileStorage, array $selectedActions): ?string
    {
        if ($fileStorage->scheduledBackups()->exists()) {
            return null;
        }

        $message = 'File deleted.';
        if ($fileStorage->is_directory) {
            $message = 'Directory deleted.';
        } elseif ($fileStorage->is_host_file) {
            $message = 'Host file mount removed.';
        }
        if ($fileStorage->is_detached_from_compose) {
            $message = 'Storage record deleted. The files on the server stay.';
        }
        $deletedFromServer = self::canDeleteFromServer($fileStorage) && in_array('permanently_delete', $selectedActions, true);
        if ($deletedFromServer) {
            $message = $fileStorage->is_directory ? 'Directory deleted from the server.' : 'File deleted from the server.';
            $fileStorage->deleteStorageOnServer();
        }
        $fileStorage->delete();
        $this->auditStorageChange($resource, 'deleted', $fileStorage, [
            'deleted_from_server' => $deletedFromServer,
        ]);

        return $message;
    }

    /**
     * @param  array<int, string>  $changedFields
     */
    private function auditUpdate(Model $resource, LocalFileVolume $fileStorage, array $changedFields, ?string $operation = null): void
    {
        if ($changedFields === []) {
            return;
        }

        $this->auditStorageChange($resource, 'updated', $fileStorage, array_filter([
            'changed_fields' => $changedFields,
            'operation' => $operation,
        ], fn ($value) => $value !== null));
    }
}
