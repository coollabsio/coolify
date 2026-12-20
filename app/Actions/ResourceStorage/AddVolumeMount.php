<?php

namespace App\Actions\ResourceStorage;

use App\Livewire\Concerns\AuditsStorageChanges;
use App\Models\LocalPersistentVolume;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Validation\Rule;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Service\Storage::submitPersistentVolume() and its Svelte endpoint
 * (Sections\PersistentStorageSection::addVolume()): adds a Docker volume mount, either a new volume that Coolify names
 * after the resource, or an existing Docker volume of the server (external, mounted by its own name). The caller
 * authorizes `update`, validates with rules() and messages(), and checks the unavailable reason of an application.
 */
class AddVolumeMount
{
    use AsAction;
    use AuditsStorageChanges;

    public const DUPLICATE_NAME = 'The name is in use by another volume of this resource.';

    /**
     * @param  string|null  $existingVolume  the selected existing Docker volume, if any
     * @param  array<int, string>  $existingVolumes  the volumes that the server offers
     *                                               (ResourceStorageMounts::existingVolumesOnServer())
     * @return array<string, mixed>
     */
    public static function rules(?string $existingVolume = null, array $existingVolumes = []): array
    {
        return [
            'name' => ValidationPatterns::volumeNameRules(required: blank($existingVolume)),
            'existing_volume' => [
                ...ValidationPatterns::volumeNameRules(required: false),
                Rule::in($existingVolumes),
            ],
            'mount_path' => ['required', ...ValidationPatterns::volumeMountPathRules()],
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function messages(): array
    {
        return [
            ...ValidationPatterns::volumeNameMessages(),
            ...ValidationPatterns::volumeMountPathMessages(),
            'existing_volume.in' => 'The selected volume is not available on this server.',
            'existing_volume.regex' => 'The selected volume has an invalid Docker volume name.',
        ];
    }

    /**
     * @param  string|null  $existingVolume  an existing Docker volume of the server to mount instead of a new one
     * @return LocalPersistentVolume|null The new volume, or null when another volume of the resource has the name.
     */
    public function handle(Model $resource, string $name, string $mountPath, ?string $existingVolume = null): ?LocalPersistentVolume
    {
        $isExisting = filled($existingVolume);
        $volume = new LocalPersistentVolume([
            'name' => $isExisting ? $existingVolume : $resource->uuid.'-'.$name,
            'mount_path' => $mountPath,
            'host_path' => null,
            'resource_id' => $resource->id,
            'resource_type' => $resource->getMorphClass(),
            'is_external' => $isExisting,
            'is_preview_suffix_enabled' => ! $isExisting,
        ]);
        if ($volume->hasDuplicateName()) {
            return null;
        }
        $volume->save();
        $this->auditStorageChange($resource, 'created', $volume);

        return $volume;
    }
}
