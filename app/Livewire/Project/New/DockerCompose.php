<?php

namespace App\Livewire\Project\New;

use App\Actions\Project\NewResource\CreateComposeService;
use App\Models\Environment;
use App\Models\Project;
use App\Models\Service;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Component;

class DockerCompose extends Component
{
    use AuthorizesRequests;

    public string $dockerComposeRaw = '';

    public string $envFile = '';

    public array $parameters;

    public array $query;

    #[Locked]
    public ?string $createdServiceUuid = null;

    public function mount()
    {
        $this->parameters = get_route_parameters();
        $this->query = request()->query();
        if (isDev()) {
            $this->dockerComposeRaw = file_get_contents(base_path('templates/test-database-detection.yaml'));
        }
    }

    public function submit()
    {
        try {
            $this->validate([
                'dockerComposeRaw' => 'required',
            ]);
            CreateComposeService::validateCompose($this->dockerComposeRaw);

            $project = Project::ownedByCurrentTeam()->where('uuid', $this->parameters['project_uuid'])->firstOrFail();
            $environment = $project->environments()->where('uuid', $this->parameters['environment_uuid'])->firstOrFail();
            $this->authorize('create', [Service::class, $environment]);

            $destination_uuid = $this->query['destination'] ?? null;
            $destination = find_resource_destination_for_current_team($destination_uuid);
            if (! $destination) {
                throw new \Exception('Destination not found.');
            }

            if ($this->createdServiceUuid) {
                return $this->redirectToService($this->createdServiceUuid, $project, $environment);
            }

            $service = CreateComposeService::run($this->dockerComposeRaw, $this->envFile, $environment, $destination);
            $this->createdServiceUuid = $service->uuid;

            return $this->redirectToService($service->uuid, $project, $environment);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    private function redirectToService(string $serviceUuid, Project $project, Environment $environment): mixed
    {
        return redirect()->route('project.service.configuration', [
            'service_uuid' => $serviceUuid,
            'environment_uuid' => $environment->uuid,
            'project_uuid' => $project->uuid,
        ]);
    }
}
