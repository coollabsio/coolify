<?php

namespace App\Livewire\Project\New;

use App\Actions\Node\CreateClusterDockerImageWorkload;
use App\Actions\Project\NewResource\CreateClusterResource;
use App\Actions\Project\NewResource\CreateDockerImageApplication;
use App\Models\Application;
use App\Models\NodeWorkload;
use App\Models\Project;
use App\Support\ClusterTargets;
use App\Support\ValidationPatterns;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;
use RuntimeException;

class DockerImage extends Component
{
    use AuthorizesRequests;

    public string $imageName = '';

    public string $imageTag = '';

    public string $imageSha256 = '';

    public string $name = '';

    public string $deploymentTarget = '';

    /** @var array<int, array{value: string, label: string, disabled: bool}> */
    public array $deploymentTargets = [];

    public array $parameters;

    public array $query;

    public function mount()
    {
        $this->parameters = get_route_parameters();
        $this->query = request()->query();
        $this->loadDeploymentTargets();
    }

    public function loadDeploymentTargets(): void
    {
        ['value' => $this->deploymentTarget, 'options' => $this->deploymentTargets] = ClusterTargets::imageOptions($this->query);
    }

    /**
     * Auto-parse image name when user pastes a complete Docker image reference
     * Examples:
     * - nginx:stable-alpine3.21-perl@sha256:4e272eef...
     * - ghcr.io/user/app:v1.2.3
     * - nginx@sha256:abc123...
     */
    public function updatedImageName(): void
    {
        if (empty($this->imageName)) {
            return;
        }

        ['imageName' => $this->imageName, 'imageTag' => $this->imageTag, 'imageSha256' => $this->imageSha256]
            = CreateDockerImageApplication::splitReference($this->imageName, $this->imageTag, $this->imageSha256);
    }

    public function submit()
    {
        $this->validate([
            'deploymentTarget' => ['required', 'string', 'regex:/^(cluster|node|destination):.+$/'],
            'imageName' => ValidationPatterns::dockerImageNameRules(required: true),
            'imageTag' => ValidationPatterns::dockerImageTagRules(),
            'imageSha256' => ['nullable', 'string', 'regex:/^[a-f0-9]{64}$/i'],
            'name' => ValidationPatterns::nameRules(required: false),
        ]);

        // Validate that either tag or sha256 is provided, but not both
        if ($this->imageTag && $this->imageSha256) {
            $this->addError('imageTag', 'Provide either a tag or SHA256 digest, not both.');
            $this->addError('imageSha256', 'Provide either a tag or SHA256 digest, not both.');

            return;
        }

        [$targetType, $targetUuid] = explode(':', $this->deploymentTarget, 2);
        if (in_array($targetType, ['cluster', 'node'], true)) {
            abort_unless(nodesEnabled(), 404);
            $project = Project::ownedByCurrentTeam()->where('uuid', $this->parameters['project_uuid'])->firstOrFail();
            $environment = $project->environments()->where('uuid', $this->parameters['environment_uuid'])->firstOrFail();
            $this->authorize('create', [NodeWorkload::class, $environment]);
            [$cluster, $targetNode] = ClusterTargets::resolve($project, $this->deploymentTarget);
            try {
                $created = CreateClusterDockerImageWorkload::run(
                    $project,
                    $environment,
                    $cluster,
                    CreateDockerImageApplication::imageReference($this->imageName, $this->imageTag, $this->imageSha256),
                    auth()->user(),
                    $targetNode,
                    $this->name,
                );
            } catch (RuntimeException $exception) {
                $this->addError('imageName', $exception->getMessage());

                return;
            }

            // Like v4 applications: creating does not deploy. The user deploys from the application page.
            return redirectRoute($this, ...CreateClusterResource::createdRoute($project, $environment, $created['workload']));
        }

        $destination = find_resource_destination_for_current_team($targetUuid);
        if (! $destination) {
            throw new \Exception('Destination not found.');
        }

        $project = Project::ownedByCurrentTeam()->where('uuid', $this->parameters['project_uuid'])->firstOrFail();
        $environment = $project->environments()->where('uuid', $this->parameters['environment_uuid'])->firstOrFail();
        $this->authorize('create', [Application::class, $environment]);

        $application = CreateDockerImageApplication::run($this->imageName, $this->imageTag, $this->imageSha256, $environment, $destination);

        return redirectRoute($this, 'project.application.configuration', [
            'application_uuid' => $application->uuid,
            'environment_uuid' => $environment->uuid,
            'project_uuid' => $project->uuid,
        ]);
    }

    public function render()
    {
        return view('livewire.project.new.docker-image');
    }
}
