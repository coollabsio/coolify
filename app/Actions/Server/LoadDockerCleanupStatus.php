<?php

namespace App\Actions\Server;

use App\Models\DockerCleanupExecution;
use App\Models\Server;
use Cron\CronExpression;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Cache;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The "Docker cleanup may be stalled" state of the Docker Cleanup page of a server (Livewire\Server\DockerCleanup and
 * Web\Server\ServerDockerCleanupController).
 */
class LoadDockerCleanupStatus
{
    use AsAction;

    /**
     * @return array{isCleanupStale: bool, lastExecutionTime: string|null, isSchedulerHealthy: bool}
     */
    public function handle(Server $server): array
    {
        return [
            'isCleanupStale' => self::isCleanupStale($server),
            'lastExecutionTime' => self::lastExecutionTime($server),
            'isSchedulerHealthy' => self::isSchedulerHealthy(),
        ];
    }

    /**
     * The last cleanup is older than two intervals of the schedule (at least 10 minutes).
     */
    public static function isCleanupStale(Server $server): bool
    {
        try {
            $lastExecution = DockerCleanupExecution::where('server_id', $server->id)
                ->orderBy('created_at', 'desc')
                ->first();

            if (! $lastExecution) {
                return false;
            }

            $frequency = $server->settings->docker_cleanup_frequency ?? '0 0 * * *';
            if (isset(VALID_CRON_STRINGS[$frequency])) {
                $frequency = VALID_CRON_STRINGS[$frequency];
            }

            $cron = new CronExpression($frequency);
            $now = Carbon::now();
            $nextRun = Carbon::parse($cron->getNextRunDate($now));
            $afterThat = Carbon::parse($cron->getNextRunDate($nextRun));
            $intervalMinutes = $nextRun->diffInMinutes($afterThat);

            $threshold = max($intervalMinutes * 2, 10);

            return Carbon::parse($lastExecution->created_at)->diffInMinutes($now) > $threshold;
        } catch (\Throwable) {
            return false;
        }
    }

    public static function lastExecutionTime(Server $server): ?string
    {
        return DockerCleanupExecution::where('server_id', $server->id)
            ->orderBy('created_at', 'desc')
            ->first()
            ?->created_at
            ?->diffForHumans();
    }

    public static function isSchedulerHealthy(): bool
    {
        return Cache::get('scheduled-job-manager:heartbeat') !== null;
    }
}
