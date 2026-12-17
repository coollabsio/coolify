<?php

namespace App\Actions\Database;

use App\Actions\Server\CleanupDocker;
use App\Events\ServiceStatusChanged;
use App\Jobs\NotifyResourceStoppedJob;
use App\Models\BaseModel;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use Lorisleiva\Actions\Concerns\AsAction;

class StopDatabase
{
    use AsAction;

    /**
     * @return string|null the error, or null when the database stopped
     */
    public function handle(StandaloneRedis|StandalonePostgresql|StandaloneMongodb|StandaloneMysql|StandaloneMariadb|StandaloneKeydb|StandaloneDragonfly|StandaloneClickhouse|StandaloneSqlite $database, bool $dockerCleanup = true, bool $resetRestartCount = true, bool $removeContainer = true, bool $keepAnonymousDataVolume = true): ?string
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
            $this->stopContainer($database, $database->uuid, 30, $removeContainer);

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

            return null;
        } catch (\Exception $e) {
            return 'Database stop failed: '.$e->getMessage();
        } finally {
            ServiceStatusChanged::dispatch($database->environment->project->team->id);
        }

    }

    private function stopContainer(BaseModel $database, string $containerName, int $timeout = 30, bool $removeContainer = true): void
    {
        $server = $database->destination->server;
        // A container that was never created is already stopped. Any other error throws, so the database
        // is not marked as exited while its container still runs.
        $commands = [dockerCommandIgnoringError(dockerStopCommand($timeout, escapeshellarg($containerName), $server), 'No such container:')];
        if ($removeContainer) {
            $commands[] = dockerRemoveCommand($containerName);
        }
        instant_remote_process(command: $commands, server: $server);
    }
}
