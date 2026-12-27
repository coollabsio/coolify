<?php

namespace App\Services;

use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use stdClass;

/**
 * The jobs that failed in Horizon or in a Go worker, as backend/internal/horizon/failed.go reads them. A failed job stays
 * for one day (cleanup:database).
 *
 * @phpstan-type FailedJob array{uuid: string, class: string, error: string, failed_at: int}
 * @phpstan-type FailedJobDetails array{uuid: string, class: string, error: string, failed_at: int, queue: ?string, tags: list<string>, exception: string}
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
            ->map($this->summary(...))->all();
    }

    /**
     * One failed job with the full exception. The arguments can hold secrets, so they are not in it. The tags name the
     * records of the job, for example App\Models\Server:0.
     *
     * @return FailedJobDetails|null
     */
    public function find(string $uuid): ?array
    {
        $job = DB::table('failed_jobs')->where('uuid', $uuid)->first();
        if ($job === null) {
            return null;
        }
        $payload = json_decode($job->payload, true);
        // Go writes each of its jobs with the queue "high", and the real one in the data. Older rows have none there.
        $queue = data_get($payload, 'data.queue') ?: (data_get($payload, 'data.class') ? null : $job->queue);

        return [
            ...$this->summary($job),
            'queue' => is_string($queue) ? $queue : null,
            'tags' => array_values(array_filter(Arr::wrap(data_get($payload, 'tags')), is_string(...))),
            'exception' => $job->exception,
        ];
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

    /**
     * @return FailedJob
     */
    private function summary(stdClass $job): array
    {
        return [
            'uuid' => $job->uuid,
            'class' => $this->class($job),
            'error' => mb_substr(Str::before($job->exception, "\n"), 0, 500),
            'failed_at' => strtotime($job->failed_at.' UTC'),
        ];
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
