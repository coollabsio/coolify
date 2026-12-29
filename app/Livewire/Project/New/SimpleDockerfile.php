<?php

namespace App\Livewire\Project\New;

use App\Actions\Project\NewResource\CreateDockerfileApplication;
use App\Models\Application;
use App\Models\Project;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class SimpleDockerfile extends Component
{
    use AuthorizesRequests;

    public string $dockerfile = '';

    public array $parameters;

    public array $query;

    public function mount()
    {
        $this->parameters = get_route_parameters();
        $this->query = request()->query();
        if (isDev()) {
            $this->dockerfile = 'FROM nginx
EXPOSE 80
CMD ["nginx", "-g", "daemon off;"]
';
        }
    }

    public function submit()
    {
        $this->validate([
            'dockerfile' => 'required',
        ]);
        $destination_uuid = $this->query['destination'] ?? null;
        $destination = find_resource_destination_for_current_team($destination_uuid);
        if (! $destination) {
            throw new \Exception('Destination not found.');
        }

        $project = Project::ownedByCurrentTeam()->where('uuid', $this->parameters['project_uuid'])->firstOrFail();
        $environment = $project->environments()->where('uuid', $this->parameters['environment_uuid'])->firstOrFail();
        $this->authorize('create', [Application::class, $environment]);

        try {
            $application = CreateDockerfileApplication::run($this->dockerfile, $environment, $destination);
        } catch (AuthorizationException $e) {
            return handleError($e, $this);
        }

        return redirect()->route('project.application.configuration', [
            'application_uuid' => $application->uuid,
            'environment_uuid' => $environment->uuid,
            'project_uuid' => $project->uuid,
        ]);
    }
}
