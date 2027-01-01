<?php

namespace App\Traits;

use App\Actions\Project\NewResource\CreateClusterResource;
use App\Models\Environment;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\NodeWorkload;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Services\NodeStack\NodeStackGitSource;
use App\Support\ClusterGitForm;
use App\Support\ClusterTargets;
use Illuminate\Auth\Access\AuthorizationException;
use Throwable;

/**
 * The cluster part of the v4 private repository pages: the deployment target,
 * the build options, and the create step. The page supplies the repository
 * and its Git source.
 */
trait CreatesClusterGitApplication
{
    public string $deploymentTarget = '';

    /** @var array<int, array{value: string, label: string, disabled: bool}> */
    public array $deploymentTargets = [];

    public string $build_pack = 'railpack';

    public ?string $base_directory = '/';

    public string $dockerfileLocation = 'Dockerfile';

    public string $publishDirectory = '';

    public string $composeLocation = NodeStackGitSource::DEFAULT_COMPOSE_LOCATION;

    /** Where the services of a Compose stack run: `one` server, or `spread` across the cluster. */
    public string $stackPlacement = 'one';

    public array $parameters = [];

    protected function mountClusterTarget(): void
    {
        abort_unless(nodesEnabled(), 404);
        $this->parameters = get_route_parameters();
        $this->deploymentTargets = ClusterTargets::options();
        $this->deploymentTarget = ClusterTargets::valueFromQuery(request()->query());
    }

    /** The project of the page, from the team of the session; the source must belong to its team. */
    protected function clusterProject(): Project
    {
        return Project::ownedByCurrentTeam()->where('uuid', $this->parameters['project_uuid'])->firstOrFail();
    }

    /** The environment of the page, in the project of the page. */
    protected function clusterEnvironment(): Environment
    {
        return $this->clusterProject()->environments()->where('uuid', $this->parameters['environment_uuid'])->firstOrFail();
    }

    protected function authorizeClusterCredentials(): void
    {
        $this->authorize('create', [NodeWorkload::class, $this->clusterEnvironment()]);
        $this->authorize('useTeamCredentials');
    }

    /** @return array<string, mixed> */
    protected function clusterBuildRules(): array
    {
        return ClusterGitForm::buildRules();
    }

    /**
     * Reads the branch with the credential first, so a missing access fails here and not at the first build.
     *
     * @param  string  $errorField  The field that shows a Git or create error.
     */
    protected function createClusterGitApplication(string $repository, string $branch, GithubApp|GitlabApp|GiteaApp|PrivateKey|null $credential, string $errorField)
    {
        $project = $this->clusterProject();
        $environment = $project->environments()->where('uuid', $this->parameters['environment_uuid'])->firstOrFail();
        $this->authorizeClusterCredentials();
        $target = ClusterTargets::resolve($project, $this->deploymentTarget);

        try {
            $created = ClusterGitForm::create($project, $environment, $target, auth()->user(), $repository, $branch, [
                'build_pack' => $this->build_pack,
                'base_directory' => $this->base_directory,
                'dockerfileLocation' => $this->dockerfileLocation,
                'publishDirectory' => $this->publishDirectory,
                'composeLocation' => $this->composeLocation,
                'stackPlacement' => $this->stackPlacement,
            ], $credential);
        } catch (AuthorizationException $exception) {
            throw $exception;
        } catch (Throwable $exception) {
            $this->addError($errorField, $exception->getMessage());

            return null;
        }

        // Like v4 applications: creating does not deploy. The user deploys from the application page.
        return redirectRoute($this, ...CreateClusterResource::createdRoute($project, $environment, $created));
    }
}
