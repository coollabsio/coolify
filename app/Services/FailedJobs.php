<?php

namespace App\Services;

use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use stdClass;

/**
 * The jobs that failed in Horizon or in a Go worker, as backend/internal/horizon/failed.go reads them. A failed job stays
 * for one day (cleanup:database).
 *
 * @phpstan-type FailedJob array{uuid: string, class: string, error: string, failed_at: int}
 */
class FailedJobs
{
    public const LIMIT = 100;

    /**
     * The newest failed jobs. The error is the first line of the exception. The arguments of a job can hold secrets, so
     * they are not in the list.
     *
     * @return list<FailedJob>
     */
    public function latest(): array
    {
        return DB::table('failed_jobs')->orderByDesc('id')->limit(self::LIMIT)->get()
            ->map(fn (stdClass $job): array => [
                'uuid' => $job->uuid,
                'class' => $this->class($job),
                'error' => mb_substr(Str::before($job->exception, "\n"), 0, 500),
                'failed_at' => strtotime($job->failed_at.' UTC'),
            ])->all();
    }

    /**
     * Queue the job again. Returns false when there is no such failed job.
     */
    public function retry(string $uuid, string $source): bool
    {
        $job = DB::table('failed_jobs')->where('uuid', $uuid)->first();
        if ($job === null) {
            return false;
        }
        Artisan::call('queue:retry', ['id' => [$uuid]]);
        $this->audit("{$source}.failed_job.retried", $job);

        return true;
    }

    /**
     * Delete the job. Returns false when there is no such failed job.
     */
    public function delete(string $uuid, string $source): bool
    {
        $job = DB::table('failed_jobs')->where('uuid', $uuid)->first();
        if ($job === null) {
            return false;
        }
        DB::table('failed_jobs')->where('uuid', $uuid)->delete();
        $this->audit("{$source}.failed_job.deleted", $job);

        return true;
    }

    private function audit(string $event, stdClass $job): void
    {
        auditLog($event, ['team_id' => null, 'resource' => 'instance', 'failed_job_uuid' => $job->uuid, 'job' => $this->class($job)]);
    }

    /**
     * A job that Go gave to PHP has its class in the data.
     */
    private function class(stdClass $job): string
    {
        $payload = json_decode($job->payload, true);
        $class = data_get($payload, 'data.class') ?? data_get($payload, 'displayName');

        return is_string($class) && $class !== '' ? $class : 'Unknown';
    }
}
