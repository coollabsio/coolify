<?php

namespace App\Livewire\Project;

use App\Actions\Project\CloneEnvironment;
use App\Models\Environment;
use App\Models\Project;
use App\Models\Server;
use App\Services\SecretManagers\ResourceSecretManager;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Gate;
use Livewire\Component;

class CloneMe extends Component
{
    use AuthorizesRequests;

    public string $project_uuid;

    public string $environment_uuid;

    public int $project_id;

    public Project $project;

    public $environments;

    public $servers;

    public ?Environment $environment = null;

    public ?int $selectedServer = null;

    public ?string $selectedDestination = null;

    public ?Server $server = null;

    public $resources = [];

    public string $newName = '';

    public bool $cloneVolumeData = false;

    protected function messages(): array
    {
        return CloneEnvironment::messages();
    }

    public function mount($project_uuid)
    {
        $this->project_uuid = $project_uuid;
        $this->project = Project::ownedByCurrentTeam()->where('uuid', $project_uuid)->firstOrFail();
        $this->environment = $this->project->environments->where('uuid', $this->environment_uuid)->first();
        $this->project_id = $this->project->id;
        $this->servers = Server::query()
            ->where('team_id', $this->project->team_id)
            ->get()
            ->reject(fn ($server) => $server->isBuildServer())
            ->filter(fn ($server) => Gate::allows('placeResource', $server))
            ->values();
        $this->newName = str(clone_resource_name($this->project->name, new_public_id()))->slug();
    }

    public function toggleVolumeCloning(bool $value)
    {
        $this->cloneVolumeData = $value;
    }

    public function render()
    {
        return view('livewire.project.clone-me', [
            'omittedSources' => $this->omittedSources(),
        ]);
    }

    private function omittedSources(): array
    {
        if (! $this->environment || $this->environment->project_id !== $this->project->id || ! Gate::allows('update', $this->project)) {
            return [];
        }

        return app(ResourceSecretManager::class)->sourcesOmittedByClone($this->environment);
    }

    public function selectServer($server_id, $destination_uuid)
    {
        if ($server_id == $this->selectedServer && $destination_uuid === $this->selectedDestination) {
            $this->selectedServer = null;
            $this->selectedDestination = null;
            $this->server = null;

            return;
        }
        $this->selectedServer = $server_id;
        $this->selectedDestination = $destination_uuid;
        $this->server = $this->servers->where('id', $server_id)->first();
    }

    public function clone(string $type)
    {
        try {
            $this->authorize('update', $this->project);
            $this->validate(CloneEnvironment::rules());
            [$project, $environment] = CloneEnvironment::run(
                auth()->user(),
                $this->project,
                $this->environment,
                $type,
                $this->newName,
                $this->selectedDestination,
                $this->cloneVolumeData,
            );
        } catch (\Exception $e) {
            handleError($e, $this);

            return;
        }

        return redirect()->route('project.resource.index', [
            'project_uuid' => $project->uuid,
            'environment_uuid' => $environment->uuid,
        ]);
    }
}
