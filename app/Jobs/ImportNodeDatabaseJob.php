<?php

namespace App\Jobs;

use App\Actions\Node\BackupNodeVolume;
use App\Actions\Node\ImportNodeDatabase;
use App\Actions\Node\RestoreNodeDatabase;
use App\Models\NodeWorkload;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Queue\Middleware\WithoutOverlapping;
use Throwable;

/** Imports an uploaded file or a file in team S3 into a cluster database (decision 0034) and records the outcome for the import page. */
class ImportNodeDatabaseJob implements ShouldQueue
{
    use Queueable;

    public int $tries = 1;

    public int $timeout = ImportNodeDatabase::TIMEOUT_SECONDS + 120;

    /** @param  array{type: string, upload_id?: string, s3_storage_id?: int, path?: string, dump_all?: bool}  $source */
    public function __construct(public int $workloadId, public array $source) {}

    /** @return list<object> */
    public function middleware(): array
    {
        // Shared: without it, Laravel adds the job class to the key, and a restore would not block an import.
        return [(new WithoutOverlapping(RestoreNodeDatabase::lockKey($this->workloadId)))->shared()->dontRelease()->expireAfter($this->timeout)];
    }

    public function handle(): void
    {
        $workload = NodeWorkload::query()->find($this->workloadId);
        if ($workload === null) {
            return;
        }
        try {
            ImportNodeDatabase::run($workload, $this->source, now()->addSeconds(ImportNodeDatabase::TIMEOUT_SECONDS));
            ImportNodeDatabase::record($workload, ['state' => 'succeeded', 'error' => '']);
        } catch (Throwable $exception) {
            ImportNodeDatabase::record($workload, ['state' => 'failed', 'error' => BackupNodeVolume::redactUrls($exception->getMessage())]);
        }
    }

    public function failed(?Throwable $exception): void
    {
        $workload = NodeWorkload::query()->find($this->workloadId);
        if ($workload === null) {
            return;
        }
        if (($this->source['type'] ?? null) === 'upload') {
            ImportNodeDatabase::discardUploads($workload);
        }
        ImportNodeDatabase::record($workload, ['state' => 'failed', 'error' => BackupNodeVolume::redactUrls($exception?->getMessage() ?? 'The import worker stopped.')]);
    }
}
