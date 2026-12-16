<?php

namespace App\Actions\Database;

use App\Actions\Server\CleanupDocker;
use App\Events\ServiceStatusChanged;
use App\Jobs\NotifyResourceStoppedJob;
use App\Models\BaseModel;
use App\Models\StandaloneCassandra;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneInfluxdb;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use App\Support\StopProgress;
use Lorisleiva\Actions\Concerns\AsAction;

class StopDatabase
{
    use AsAction;

    public const STOP_TIMEOUT_SECONDS = 30;

    public function handle(StandaloneRedis|StandalonePostgresql|StandaloneMongodb|StandaloneMysql|StandaloneMariadb|StandaloneKeydb|StandaloneDragonfly|StandaloneClickhouse|StandaloneInfluxdb|StandaloneCassandra|StandaloneSqlite $database, bool $dockerCleanup = true, bool $resetRestartCount = true, bool $removeContainer = true, bool $keepAnonymousDataVolume = true): string
    {
        try {
            $server = $database->destination->server;
            if (! $server->isFunctional()) {
                return 'Server is not functional';
            }

            // A removed container loses the link to the unnamed volume that holds the current data.
            if ($removeContainer && $keepAnonymousDataVolume && $database instanceof StandaloneClickhouse && $database->anonymousDataVolume() !== null) {
                $removeContainer = false;
            }

            NotifyResourceStoppedJob::expectStop($database);
            StopProgress::start($database, self::STOP_TIMEOUT_SECONDS);
            $this->stopContainer($database, $database->uuid, self::STOP_TIMEOUT_SECONDS, $removeContainer);

            // Reset restart tracking when database is manually stopped
            $database->update(['status' => 'exited']);
            if ($resetRestartCount) {
                $database->update([
                    'restart_count' => 0,
                    'last_restart_at' => null,
                    'last_restart_type' => null,
                ]);
            }

            if ($dockerCleanup) {
                CleanupDocker::dispatchAfterStop($server);
            }

            if ($database->is_public) {
                StopDatabaseProxy::run($database);
            }

            return 'Database stopped successfully';
        } catch (\Exception $e) {
            return 'Database stop failed: '.$e->getMessage();
        } finally {
            StopProgress::finish($database);
            ServiceStatusChanged::dispatch($database->environment->project->team->id);
        }

    }

    private function stopContainer(BaseModel $database, string $containerName, int $timeout = 30, bool $removeContainer = true): void
    {
        $server = $database->destination->server;
        $commands = [dockerStopCommand($timeout, $containerName, $server)];
        if ($removeContainer) {
            $commands[] = "docker rm -f $containerName";
        }
        instant_remote_process(command: $commands, server: $server, throwError: false);
    }
}
