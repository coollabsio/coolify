<?php

namespace App\Jobs;

use League\Flysystem\UnableToRetrieveMetadata;
use Livewire\Features\SupportFileUploads\FileUploadConfiguration;

/**
 * Livewire deletes old temporary uploads only when a later upload finishes, which fails when the disk is full.
 */
class CleanupLivewireTemporaryUploads
{
    public const MAX_AGE_MINUTES = 60;

    public function handle(): void
    {
        $storage = FileUploadConfiguration::storage();
        $cutoff = now()->subMinutes(self::MAX_AGE_MINUTES)->getTimestamp();

        foreach ($storage->allFiles(FileUploadConfiguration::path()) as $file) {
            try {
                $lastModified = $storage->lastModified($file);
            } catch (UnableToRetrieveMetadata $e) {
                // Livewire can delete the file after it was listed.
                if ($storage->exists($file)) {
                    throw $e;
                }

                continue;
            }

            if ($lastModified < $cutoff) {
                $storage->delete($file);
            }
        }
    }
}
