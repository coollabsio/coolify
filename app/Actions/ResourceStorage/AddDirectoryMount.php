<?php

namespace App\Actions\ResourceStorage;

use App\Livewire\Concerns\AuditsStorageChanges;
use App\Models\LocalFileVolume;
use App\Support\ResourceStorageMounts;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Service\Storage::submitFileStorageDirectory() and its Svelte endpoint: binds a host directory. The
 * caller authorizes `update` and validates with rules(). Invalid paths throw.
 */
class AddDirectoryMount
{
    use AsAction;
    use AuditsStorageChanges;

    /**
     * @return array<string, string>
     */
    public static function rules(): array
    {
        return [
            'file_storage_directory_source' => 'required|string',
            'file_storage_directory_destination' => 'required|string',
        ];
    }

    public function handle(Model $resource, string $source, string $destination): LocalFileVolume
    {
        $hostPath = ResourceStorageMounts::hostPath($resource);
        $source = LocalFileVolume::resolveHostPath($hostPath, $source, 'storage source path');
        $destination = validateFileMountPath($destination, 'storage destination path');
        LocalFileVolume::assertHostPathOnServer($hostPath, $source, ResourceStorageMounts::server($resource), isDirectory: true);

        $directoryVolume = LocalFileVolume::create([
            'fs_path' => $source,
            'mount_path' => $destination,
            'is_directory' => true,
            'resource_id' => $resource->id,
            'resource_type' => get_class($resource),
        ]);
        $this->auditStorageChange($resource, 'created', $directoryVolume);

        return $directoryVolume;
    }
}
