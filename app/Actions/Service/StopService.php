<?php

namespace App\Actions\Service;

use App\Actions\Server\CleanupDocker;
use App\Enums\ProcessStatus;
use App\Events\ServiceStatusChanged;
use App\Jobs\NotifyResourceStoppedJob;
use App\Models\Server;
use App\Models\Service;
use App\Support\StopProgress;
use Lorisleiva\Actions\Concerns\AsAction;
use Spatie\Activitylog\Models\Activity;

class StopService
{
    use AsAction;

    public string $jobQueue = 'high';

    public function handle(Service $service, bool $deleteConnectedNetworks = false, bool $dockerCleanup = true)
    {
        try {
            // Cancel any in-progress deployment activities so status doesn't stay stuck at "starting"
            Activity::where('properties->type_uuid', $service->uuid)
                ->where(function ($q) {
                    $q->where('properties->status', ProcessStatus::IN_PROGRESS->value)
                        ->orWhere('properties->status', ProcessStatus::QUEUED->value);
                })
                ->each(function ($activity) {
                    $activity->properties = $activity->properties->put('status', ProcessStatus::CANCELLED->value);
                    $activity->save();
                });

            // The server is null once it is deleted (for example "Delete server" with all resources).
            $server = $service->destination?->server;
            if (! $server?->isFunctional()) {
                return 'Server is not functional';
            }

            $containersToStop = [];
            $applications = $service->applications()->get();
            foreach ($applications as $application) {
                NotifyResourceStoppedJob::expectStop($application);
                $containersToStop[] = "{$application->name}-{$service->uuid}";
            }
            $dbs = $service->databases()->get();
            foreach ($dbs as $db) {
                NotifyResourceStoppedJob::expectStop($db);
                $containersToStop[] = "{$db->name}-{$service->uuid}";
            }

            [$stopCommand, $removeCommand] = self::stopContainersCommands($containersToStop, $server);
            if (! empty($containersToStop)) {
                StopProgress::start($service, self::stopTimeoutSeconds(count($containersToStop)));
                $this->runIgnoringMissingContainers($stopCommand, $server);
            }

            $applications->each(function ($application): void {
                $application->update(['status' => 'exited']);
                $application->resetRestartLimit();
            });
            $dbs->each(function ($database): void {
                $database->update(['status' => 'exited']);
            });

            // The containers are stopped at this point, so a failed removal keeps the exited status and only reports the error.
            if (! empty($containersToStop)) {
                $this->runIgnoringMissingContainers($removeCommand, $server);
            }

            if ($deleteConnectedNetworks) {
                $service->deleteConnectedNetworks();
            }
            if ($dockerCleanup) {
                CleanupDocker::dispatchAfterStop($server);
            }
        } catch (\Exception $e) {
            return $e->getMessage();
        } finally {
            StopProgress::finish($service);
            $teamId = $service->environment?->project?->team?->id;
            if ($teamId !== null) {
                ServiceStatusChanged::dispatch($teamId);
            }
        }
    }

    /**
     * A container that was never created is already stopped. Any other error (for example a failed SSH
     * connection) throws, so the service is not marked as exited while its containers still run.
     */
    private function runIgnoringMissingContainers(string $command, Server $server): void
    {
        instant_remote_process(command: [dockerCommandIgnoringError($command, 'No such container:')], server: $server);
    }

    /**
     * Docker stops the containers in parallel, so this is also the time that the whole stop can take.
     */
    public static function stopTimeoutSeconds(int $containerCount): int
    {
        return $containerCount > 5 ? 10 : 30;
    }

    /**
     * @param  list<string>  $containersToStop
     * @return list<string>
     */
    public static function stopContainersCommands(array $containersToStop, Server $server): array
    {
        $timeout = self::stopTimeoutSeconds(count($containersToStop));
        $containerList = implode(' ', array_map('escapeshellarg', $containersToStop));

        return [
            dockerStopCommand($timeout, $containerList, $server),
            "docker rm -f $containerList",
        ];
    }
}
