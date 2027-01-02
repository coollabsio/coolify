<?php

namespace App\Actions\Service;

use App\Actions\Shared\EnsureContentFilesOnServer;
use App\Events\ServiceStartFinished;
use App\Jobs\CoolifyTask;
use App\Jobs\NotifyResourceStoppedJob;
use App\Jobs\ScanResourceImagesJob;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Services\ImageScan\ImageStartPin;
use Lorisleiva\Actions\Concerns\AsAction;
use Spatie\Activitylog\Contracts\Activity;

class DeployServiceApplication
{
    use AsAction;

    public string $jobQueue = 'high';

    public function handle(ServiceApplication|ServiceDatabase $serviceApplication, bool $pullLatestImages = false, bool $forceRebuild = false): Activity
    {
        $service = $serviceApplication->service;
        $composeServiceName = $serviceApplication->name;
        NotifyResourceStoppedJob::expectStop($serviceApplication);

        $service->parse();
        StartService::queueFileStorageSync($service);
        $service->saveComposeConfigs(forStart: true);
        $service->isConfigurationChanged(save: true);

        $workdir = $service->workdir();
        $composeFile = "{$workdir}/docker-compose.yml";
        $safeWorkdir = escapeshellarg($workdir);
        $safeComposeFile = escapeshellarg($composeFile);
        $safeProjectName = escapeshellarg($service->uuid);
        $safeComposeServiceName = escapeshellarg($composeServiceName);

        $commands = collect([
            'echo '.escapeshellarg("Saved configuration files to {$workdir}."),
            'touch '.escapeshellarg("{$workdir}/.env"),
            ...EnsureContentFilesOnServer::echoCommands($serviceApplication->fileStorages()->get(), $service->server),
            ...StartService::composeVolumeWarningCommands($service),
        ]);

        if ($pullLatestImages) {
            $commands->push('echo Pulling image for service.');
            $commands->push(serverDockerConfigPrefix($service->server)."docker compose --project-directory {$safeWorkdir} -f {$safeComposeFile} --project-name {$safeProjectName} pull {$safeComposeServiceName} < /dev/null");
        }

        // After the pull: the scanned build of a "Pull latest" security update keeps the tag of the compose file.
        $commands->push(...ImageStartPin::commands(ImageStartPin::take($service), serverDockerConfigPrefix($service->server)));

        if ($service->networks()->count() > 0) {
            $commands->push('echo Creating Docker network.');
            $commands->push("docker network inspect {$safeProjectName} >/dev/null 2>&1 || docker network create --attachable {$safeProjectName}");
        }

        $connectToPredefinedNetwork = (bool) data_get($service, 'connect_to_docker_network');
        $upCommand = serverDockerConfigPrefix($service->server)."docker compose --project-directory {$safeWorkdir} -f {$safeComposeFile} --project-name {$safeProjectName} up -d --no-deps";
        if ($forceRebuild) {
            $upCommand .= ' --build';
        }
        if ($connectToPredefinedNetwork) {
            $upCommand .= ' --no-start';
        }
        // No stdin for Compose prompts: they would read the next script lines (see StartService).
        $upCommand .= " {$safeComposeServiceName} < /dev/null";
        $commands->push(...StartService::removeContainersWithRemovedVolumesCommands($service, $composeServiceName));
        $commands->push('echo Starting service container.');
        $commands->push($upCommand);

        if ($connectToPredefinedNetwork) {
            // Connect to the predefined network before the container starts (see StartService).
            $serviceConfig = data_get(parseDockerComposeYaml($service->docker_compose ?? ''), ['services', $composeServiceName]);
            if ($command = StartService::predefinedNetworkConnectCommand($service, $composeServiceName, $serviceConfig)) {
                $commands->push($command);
            }
            $commands->push('docker start '.escapeshellarg("{$composeServiceName}-{$service->uuid}").' >/dev/null');
        }

        $commands->push(dockerProxyNetworkConnectCommand($service->uuid));

        $activity = remote_process($commands->toArray(), $service->server, type_uuid: $service->uuid, callEventOnFinish: 'ServiceStartFinished', callEventData: ServiceStartFinished::dataFor($service), timeout: CoolifyTask::longRunningTimeoutSeconds(), queue: deployment_queue());
        ScanResourceImagesJob::dispatchAfterStart($service);

        return $activity;
    }
}
