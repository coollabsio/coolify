<?php

namespace App\Actions\ResourceStorage;

use App\Livewire\Concerns\AuditsStorageChanges;
use App\Models\LocalPersistentVolume;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Service\Storage::submitPersistentVolume() and its Svelte endpoint
 * (Sections\PersistentStorageSection::addVolume()): adds a Docker volume mount. The caller authorizes `update`,
 * validates with rules() and messages(), and checks the unavailable reason of an application.
 */
class AddVolumeMount
{
    use AsAction;
    use AuditsStorageChanges;

    public const DUPLICATE_NAME = 'The name is in use by another volume of this resource.';

    /**
     * @return array<string, mixed>
     */
    public static function rules(): array
    {
        return [
            'name' => ValidationPatterns::volumeNameRules(),
            'mount_path' => ['required', ...ValidationPatterns::volumeMountPathRules()],
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function messages(): array
    {
        return [...ValidationPatterns::volumeNameMessages(), ...ValidationPatterns::volumeMountPathMessages()];
    }

    /**
     * @return LocalPersistentVolume|null The new volume, or null when another volume of the resource has the name.
     */
    public function handle(Model $resource, string $name, string $mountPath): ?LocalPersistentVolume
    {
        $volume = new LocalPersistentVolume([
            'name' => $resource->uuid.'-'.$name,
            'mount_path' => $mountPath,
            'host_path' => null,
            'resource_id' => $resource->id,
            'resource_type' => $resource->getMorphClass(),
        ]);
        if ($volume->hasDuplicateName()) {
            return null;
        }
        $volume->save();
        $this->auditStorageChange($resource, 'created', $volume);

        return $volume;
    }
}
