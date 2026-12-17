<?php

namespace App\Actions\ResourceStorage;

use App\Livewire\Concerns\AuditsStorageChanges;
use App\Models\LocalFileVolume;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Service\Storage::submitHostFileStorage() and its Svelte endpoint: binds an existing host file. The
 * caller authorizes `update` and validates with rules(). Invalid paths throw.
 */
class AddHostFileMount
{
    use AsAction;
    use AuditsStorageChanges;

    /**
     * @return array<string, string>
     */
    public static function rules(): array
    {
        return [
            'host_file_storage_source' => 'required|string',
            'host_file_storage_destination' => 'required|string',
        ];
    }

    public function handle(Model $resource, string $source, string $destination): LocalFileVolume
    {
        $source = validateHostFileMountPath($source, 'host file source path');
        $destination = validateFileMountPath($destination, 'host file destination path');

        $hostFileVolume = LocalFileVolume::create([
            'fs_path' => $source,
            'mount_path' => $destination,
            'content' => null,
            'is_directory' => false,
            'is_host_file' => true,
            'resource_id' => $resource->id,
            'resource_type' => get_class($resource),
        ]);
        $this->auditStorageChange($resource, 'created', $hostFileVolume);

        return $hostFileVolume;
    }
}
