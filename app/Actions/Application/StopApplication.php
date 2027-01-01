<?php

namespace App\Actions\Application;

use App\Actions\Server\CleanupDocker;
use App\Events\ApplicationStopFailed;
use App\Events\ServiceStatusChanged;
use App\Jobs\NotifyResourceStoppedJob;
use App\Models\Application;
use App\Support\StopProgress;
use Illuminate\Support\Facades\Log;
use Lorisleiva\Actions\Concerns\AsAction;

class StopApplication
{
    use AsAction;

    public string $jobQueue = 'high';

    public function handle(Application $application, bool $previewDeployments = false, bool $dockerCleanup = true, bool $resetRestartCount = true, bool $removeContainers = true): ?string
    {
        $errors = $this->stopOnEachServer($application, $previewDeployments, $dockerCleanup, $resetRestartCount, $removeContainers);

        return $errors === [] ? null : implode(' ', $errors);
    }

    /**
     * Stops the application like handle(), and returns the errors by server id, so that a caller can tell the main
     * server from the additional servers.
     *
     * @return array<int, string>
     */
    public function stopOnEachServer(Application $application, bool $previewDeployments = false, bool $dockerCleanup = true, bool $resetRestartCount = true, bool $removeContainers = true): array
    {
        NotifyResourceStoppedJob::expectStop($application, $application->settings->stopGracePeriodSeconds());
        StopProgress::start($application, $application->settings->stopGracePeriodSeconds());
        $containerPresent = ! $removeContainers;
        $servers = collect([$application->destination->server]);
        if ($application?->additional_servers?->count() > 0) {
            $servers = $servers->merge($application->additional_servers);
        }
        $errors = [];
        foreach ($servers as $server) {
            try {
                if (! $server->isFunctional()) {
                    $errors[$server->id][] = "Server {$server->name} is not functional.";

                    continue;
                }

                if ($server->isSwarm()) {
                    $containerPresent = false;
                    instant_remote_process(['docker stack rm '.escapeshellarg($application->uuid)], $server);

                    continue;
                }

                $containers = $previewDeployments
                    ? getCurrentApplicationContainerStatus($server, $application, includePullrequests: true)
                    : getCurrentApplicationContainerStatus($server, $application, 0);

                $containersToStop = $containers->pluck('Names')->toArray();
                $timeout = $application->settings->stopGracePeriodSeconds();

                foreach ($containersToStop as $containerName) {
                    $escapedContainerName = escapeshellarg($containerName);
                    $commands = [dockerStopCommand($timeout, $escapedContainerName, $server)];
                    if ($removeContainers) {
                        $commands[] = "docker rm -f {$escapedContainerName}";
                    }

                    try {
                        instant_remote_process(command: $commands, server: $server);
                    } catch (\Exception $e) {
                        $errors[$server->id][] = $e->getMessage();
                    }
                }

                if ($removeContainers && $application->build_pack === 'dockercompose') {
                    $application->deleteConnectedNetworks($server);
                }

                if ($dockerCleanup) {
                    CleanupDocker::dispatchAfterStop($server);
                }
            } catch (\Exception $e) {
                $errors[$server->id][] = $e->getMessage();
            }
        }
        StopProgress::finish($application);
        $errors = array_map(fn (array $serverErrors): string => implode(' ', $serverErrors), $errors);
        // The project of a deleted application can already be gone.
        $teamId = $application->environment?->project?->team?->id;
        if ($errors !== []) {
            $message = implode(' ', $errors);
            Log::warning('Failed to stop application', ['application_uuid' => $application->uuid, 'error' => $message]);
            if ($teamId !== null) {
                ApplicationStopFailed::dispatch($teamId, $application->uuid, $message);
            }

            return $errors;
        }

        $status = [
            'status' => 'exited',
            'container_present' => $containerPresent,
        ];
        if ($resetRestartCount) {
            $status = array_merge($status, [
                'restart_count' => 0,
                'last_restart_at' => null,
                'last_restart_type' => null,
                'restart_limit_reached' => false,
            ]);
        }
        $application->update($status);

        if ($teamId !== null) {
            ServiceStatusChanged::dispatch($teamId);
        }

        return [];
    }
}
