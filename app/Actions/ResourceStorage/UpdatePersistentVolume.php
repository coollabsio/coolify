<?php

namespace App\Actions\ResourceStorage;

use App\Models\LocalPersistentVolume;
use App\Support\ValidationPatterns;
use App\Traits\AuditsStorageChanges;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Shared\Storages\All::submit() and its Svelte endpoint: saves the name, the mount path, and
 * (when given) the preview suffix of a volume. A new name mounts another Docker volume, so a rename waits for a
 * confirmation of the same rename. An external volume keeps its name. The caller authorizes `update` and validates
 * with rules(). All::instantSave() saves only the preview suffix with savePreviewSuffix().
 */
class UpdatePersistentVolume
{
    use AsAction;
    use AuditsStorageChanges;

    public const READ_ONLY = 'readOnly';

    public const CONFIRM_RENAME = 'confirmRename';

    public const SAVED = 'saved';

    /**
     * @return array{0: array<string, mixed>, 1: array<string, string>, 2: array<string, string>} [rules, messages, attributes]
     */
    public static function rules(string $prefix): array
    {
        return [
            [
                "{$prefix}name" => ValidationPatterns::volumeNameRules(),
                "{$prefix}mountPath" => ['required', ...ValidationPatterns::volumeMountPathRules()],
                "{$prefix}isPreviewSuffixEnabled" => 'required|boolean',
            ],
            array_merge(
                ValidationPatterns::volumeNameMessages(),
                ValidationPatterns::volumeMountPathMessages("{$prefix}mountPath")
            ),
            [
                "{$prefix}name" => 'name',
                "{$prefix}mountPath" => 'mount',
            ],
        ];
    }

    /**
     * @param  bool|null  $isPreviewSuffixEnabled  null keeps the preview suffix setting
     * @param  array{storageId: int, from: string, to: string}|null  $confirmedRename  The rename that the user confirmed.
     * @return array{status: self::READ_ONLY|self::CONFIRM_RENAME|self::SAVED, rename: array{storageId: int, from: string, to: string}|null}
     */
    public function handle(Model $resource, LocalPersistentVolume $storage, string $name, string $mountPath, ?bool $isPreviewSuffixEnabled, ?array $confirmedRename): array
    {
        if ($storage->shouldBeReadOnlyInUI()) {
            return ['status' => self::READ_ONLY, 'rename' => null];
        }

        $isRename = self::renameBlockedReason($storage) === null && $name !== $storage->name;
        $rename = ['storageId' => $storage->id, 'from' => $storage->name, 'to' => $name];
        if ($isRename && $confirmedRename !== $rename) {
            return ['status' => self::CONFIRM_RENAME, 'rename' => $rename];
        }

        if ($isRename) {
            $storage->name = $name;
        }
        $storage->mount_path = $mountPath;
        if ($isPreviewSuffixEnabled !== null) {
            $storage->is_preview_suffix_enabled = $isPreviewSuffixEnabled;
        }
        $this->saveAndAudit($resource, $storage);

        return ['status' => self::SAVED, 'rename' => null];
    }

    /**
     * Why the volume name cannot change, or null when it can. The REST API uses the same rule.
     */
    public static function renameBlockedReason(LocalPersistentVolume $storage): ?string
    {
        if ($storage->is_external) {
            return 'This is an existing Docker volume and cannot be renamed.';
        }

        if ($storage->isSharedWithAnotherResource()) {
            return 'This volume is connected to a SQLite database. Unlink it on the SQLite database page to rename it.';
        }

        return null;
    }

    /**
     * Saves only the PR suffix setting. It is a Coolify setting, so it can change also on a volume that is read-only
     * in the UI.
     */
    public static function savePreviewSuffix(Model $resource, LocalPersistentVolume $storage, bool $isPreviewSuffixEnabled): void
    {
        $storage->is_preview_suffix_enabled = $isPreviewSuffixEnabled;
        (new self)->saveAndAudit($resource, $storage);
    }

    private function saveAndAudit(Model $resource, LocalPersistentVolume $storage): void
    {
        $changedFields = auditChangedFields($storage);
        $storage->save();

        if ($changedFields !== []) {
            $this->auditStorageChange($resource, 'updated', $storage, ['changed_fields' => $changedFields]);
        }
    }
}
