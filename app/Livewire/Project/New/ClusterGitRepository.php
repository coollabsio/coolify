<?php

namespace App\Livewire\Project\New;

use App\Actions\Project\NewResource\CreateClusterResource;
use App\Models\NodeWorkload;
use App\Models\Project;
use App\Services\NodeStack\NodeStackGitSource;
use App\Support\ClusterGitForm;
use App\Support\ClusterTargets;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;
use RuntimeException;

/** Creates a cluster application that Coolify builds from a public Git repository. */
class ClusterGitRepository extends Component
{
    use AuthorizesRequests;

    public string $repository = '';

    public string $branch = 'main';

    public string $buildPack = 'railpack';

    public string $baseDirectory = '/';

    public string $dockerfileLocation = 'Dockerfile';

    public string $publishDirectory = '';

    public string $composeLocation = NodeStackGitSource::DEFAULT_COMPOSE_LOCATION;

    public string $name = '';

    /** Where the services of a Compose stack run: `one` server, or `spread` across the cluster. */
    public string $stackPlacement = 'one';

    public string $deploymentTarget = '';

    /** @var array<int, array{value: string, label: string, disabled: bool}> */
    public array $deploymentTargets = [];

    public array $parameters;

    public function mount(): void
    {
        abort_unless(nodesEnabled(), 404);
        $this->parameters = get_route_parameters();
        $this->deploymentTargets = ClusterTargets::options();
        $this->deploymentTarget = ClusterTargets::valueFromQuery(request()->query());
    }

    public function submit()
    {
        $this->repository = trim($this->repository);
        $this->branch = trim($this->branch);
        $this->validate(ClusterGitForm::publicRules(), ClusterGitForm::publicMessages());

        $project = Project::ownedByCurrentTeam()->where('uuid', $this->parameters['project_uuid'])->firstOrFail();
        $environment = $project->environments()->where('uuid', $this->parameters['environment_uuid'])->firstOrFail();
        $this->authorize('create', [NodeWorkload::class, $environment]);
        $target = ClusterTargets::resolve($project, $this->deploymentTarget);

        try {
            $created = ClusterGitForm::create($project, $environment, $target, auth()->user(), $this->repository, $this->branch, [
                'name' => $this->name,
                'build_pack' => $this->buildPack,
                'base_directory' => $this->baseDirectory,
                'dockerfileLocation' => $this->dockerfileLocation,
                'publishDirectory' => $this->publishDirectory,
                'composeLocation' => $this->composeLocation,
                'stackPlacement' => $this->stackPlacement,
            ]);
        } catch (RuntimeException $exception) {
            $this->addError('repository', $exception->getMessage());

            return;
        }

        // Like v4 applications: creating does not deploy. The user deploys from the application page.
        return redirectRoute($this, ...CreateClusterResource::createdRoute($project, $environment, $created));
    }

    public function render()
    {
        return view('livewire.project.new.cluster-git-repository');
    }
}
