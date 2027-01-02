<?php

namespace App\Actions\Database;

use App\Actions\Server\CleanupDocker;
use App\Events\ServiceStatusChanged;
use App\Jobs\NotifyResourceStoppedJob;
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

    /**
     * @return string|null the error, or null when the database stopped
     */
    public function handle(StandaloneRedis|StandalonePostgresql|StandaloneMongodb|StandaloneMysql|StandaloneMariadb|StandaloneKeydb|StandaloneDragonfly|StandaloneClickhouse|StandaloneInfluxdb|StandaloneSqlite $database, bool $dockerCleanup = true, bool $resetRestartCount = true, bool $removeContainer = true, bool $keepAnonymousDataVolume = true): ?string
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
            // A container that was never created is already stopped. Any other error throws, so the database
            // is not marked as exited while its container still runs.
            instant_remote_process(
                command: [dockerCommandIgnoringError(dockerStopCommand(self::STOP_TIMEOUT_SECONDS, escapeshellarg($database->uuid), $server), 'No such container:')],
                server: $server,
            );

            // Reset restart tracking when database is manually stopped
            $database->update(['status' => 'exited']);
            if ($resetRestartCount) {
                $database->update([
                    'restart_count' => 0,
                    'last_restart_at' => null,
                    'last_restart_type' => null,
                ]);
            }

            // Also for a private database: its proxy can still run when an earlier removal failed. SQLite never has one.
            if (! $database instanceof StandaloneSqlite) {
                StopDatabaseProxy::run($database);
            }

            // The container is stopped at this point, so a failed removal keeps the exited status and only reports the error.
            if ($removeContainer) {
                instant_remote_process(command: [dockerRemoveCommand($database->uuid)], server: $server);
            }

            if ($dockerCleanup) {
                CleanupDocker::dispatchAfterStop($server);
            }

            return null;
        } catch (\Exception $e) {
            return 'Database stop failed: '.$e->getMessage();
        } finally {
            StopProgress::finish($database);
            // The project of a deleted database can already be gone.
            $teamId = $database->environment?->project?->team?->id;
            if ($teamId !== null) {
                ServiceStatusChanged::dispatch($teamId);
            }
        }

    }
}
