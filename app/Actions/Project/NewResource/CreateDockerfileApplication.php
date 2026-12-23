<?php

namespace App\Actions\Project\NewResource;

use App\Models\Application;
use App\Models\Environment;
use App\Models\GithubApp;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Services\Dns\ResourceDnsRecords;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The "Dockerfile" form of the "New resource" page. Livewire\Project\New\SimpleDockerfile and its Svelte version
 * (Web\Project\ResourceCreateController) use this action. The caller validates the Dockerfile and authorizes the user.
 */
class CreateDockerfileApplication
{
    use AsAction;

    public function handle(string $dockerfile, Environment $environment, StandaloneDocker|SwarmDocker $destination): Application
    {
        $port = get_port_from_dockerfile($dockerfile);
        if (! $port) {
            $port = 80;
        }
        $application = new Application([
            'name' => 'dockerfile-'.new_public_id(),
            'repository_project_id' => 0,
            'git_repository' => 'coollabsio/coolify',
            'git_branch' => 'main',
            'build_pack' => 'dockerfile',
            'dockerfile' => $dockerfile,
            'ports_exposes' => $port,
            'environment_id' => $environment->id,
            'destination_id' => $destination->id,
            'destination_type' => $destination->getMorphClass(),
            'health_check_enabled' => false,
            'source_id' => 0,
            'source_type' => GithubApp::class,
        ]);
        $application->save();

        $fqdn = generateUrl(server: $destination->server, random: $application->uuid);
        $application->update([
            'name' => 'dockerfile-'.$application->uuid,
            'fqdn' => $fqdn,
        ]);
        app(ResourceDnsRecords::class)->queueAutomaticRecords($application, []);

        $application->parseHealthcheckFromDockerfile(dockerfile: $dockerfile, isInit: true);

        return $application;
    }
}
