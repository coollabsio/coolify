<?php

namespace App\Jobs;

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
            if ($storage->lastModified($file) < $cutoff) {
                $storage->delete($file);
            }
        }
    }
}
