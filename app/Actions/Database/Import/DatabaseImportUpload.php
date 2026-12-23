<?php

namespace App\Actions\Database\Import;

use App\Actions\Database\StartDatabaseImport;
use App\Support\DatabaseImport\DatabaseImportException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Storage;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The staged upload of the import form (UploadController stores it under the team of the database). Livewire
 * ImportForm and Web\Database\DatabaseImportController use this action. The caller authorizes `update`.
 */
class DatabaseImportUpload
{
    use AsAction;

    /**
     * ImportForm::selectUploadedFile(): the completed upload must exist before the form selects it.
     *
     * @throws DatabaseImportException
     */
    public function handle(Model $resource): void
    {
        if (! Storage::exists(self::stagedPath($resource))) {
            throw new DatabaseImportException('The uploaded file was not found. Please upload it again.');
        }
    }

    public static function stagedPath(Model $resource): string
    {
        return "upload/{$resource->team()?->id}/{$resource->uuid}/restore";
    }

    /**
     * Deletes an upload that was not imported when the user selects another source. Skipped while an import of
     * this database runs, because that import can still copy the upload.
     */
    public static function discard(Model $resource): void
    {
        $lock = Cache::lock(StartDatabaseImport::lockKey($resource->uuid), 60);
        if (! $lock->get()) {
            return;
        }

        try {
            Storage::delete(self::stagedPath($resource));
        } finally {
            $lock->release();
        }
    }
}
