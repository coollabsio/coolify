<?php

namespace App\Actions\ResourceStorage;

use App\Livewire\Concerns\AuditsStorageChanges;
use App\Models\LocalPersistentVolume;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Shared\Storages\All::submit() and its Svelte endpoint: saves the name, the mount path, and the
 * preview suffix of a volume. A new name mounts another Docker volume, so a rename waits for a confirmation of the
 * same rename. The caller authorizes `update` and validates with rules().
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
     * @param  array{storageId: int, from: string, to: string}|null  $confirmedRename  The rename that the user confirmed.
     * @return array{status: self::READ_ONLY|self::CONFIRM_RENAME|self::SAVED, rename: array{storageId: int, from: string, to: string}|null}
     */
    public function handle(Model $resource, LocalPersistentVolume $storage, string $name, string $mountPath, bool $isPreviewSuffixEnabled, ?array $confirmedRename): array
    {
        if ($storage->shouldBeReadOnlyInUI()) {
            return ['status' => self::READ_ONLY, 'rename' => null];
        }

        $isRename = ! $storage->isSharedWithAnotherResource() && $name !== $storage->name;
        $rename = ['storageId' => $storage->id, 'from' => $storage->name, 'to' => $name];
        if ($isRename && $confirmedRename !== $rename) {
            return ['status' => self::CONFIRM_RENAME, 'rename' => $rename];
        }

        if ($isRename) {
            $storage->name = $name;
        }
        $storage->mount_path = $mountPath;
        $storage->is_preview_suffix_enabled = $isPreviewSuffixEnabled;
        $changedFields = auditChangedFields($storage);
        $storage->save();

        if ($changedFields !== []) {
            $this->auditStorageChange($resource, 'updated', $storage, ['changed_fields' => $changedFields]);
        }

        return ['status' => self::SAVED, 'rename' => null];
    }
}
