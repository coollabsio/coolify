<?php

namespace App\Actions\ResourceStorage;

use App\Livewire\Concerns\AuditsStorageChanges;
use App\Models\LocalFileVolume;
use App\Support\ResourceStorageMounts;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Service\Storage::submitFileStorage() and its Svelte endpoint: adds a file that Coolify manages on
 * the host. The caller authorizes `update` and validates with rules(). Invalid paths throw.
 */
class AddFileMount
{
    use AsAction;
    use AuditsStorageChanges;

    /**
     * @return array<string, string>
     */
    public static function rules(): array
    {
        return [
            'file_storage_path' => 'required|string',
            'file_storage_source' => 'nullable|string',
            'file_storage_content' => 'nullable|string',
        ];
    }

    public function handle(Model $resource, string $path, ?string $source, ?string $content): LocalFileVolume
    {
        $path = validateFileMountPath($path, 'file storage path');
        $hostPath = ResourceStorageMounts::hostPath($resource);

        if (filled($source)) {
            $fsPath = LocalFileVolume::resolveHostPath($hostPath, $source, 'file storage source path');
            LocalFileVolume::assertHostPathOnServer($hostPath, $fsPath, ResourceStorageMounts::server($resource), isDirectory: false);
        } else {
            $fsPath = confineFileMountPath($hostPath, $path, 'file storage path');
        }

        $fileVolume = LocalFileVolume::create([
            'fs_path' => $fsPath,
            'mount_path' => $path,
            'content' => $content,
            'is_directory' => false,
            'resource_id' => $resource->id,
            'resource_type' => get_class($resource),
        ]);
        $this->auditStorageChange($resource, 'created', $fileVolume);

        return $fileVolume;
    }
}
