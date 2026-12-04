<?php

namespace App\Traits;

use App\Actions\Node\Build\CreateClusterGitApplication;
use App\Enums\NodeWorkloadSourceType;
use App\Livewire\Project\New\DockerImage;
use App\Models\Environment;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Services\NodeStack\NodeStackGitSource;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Validation\Rule;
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
        $this->deploymentTargets = DockerImage::clusterDeploymentTargets();
        $node = request()->query('server');
        $cluster = request()->query('cluster');
        $this->deploymentTarget = is_string($node) && $node !== '' ? 'node:'.$node
            : (is_string($cluster) && $cluster !== '' ? 'cluster:'.$cluster : '');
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
        return [
            'deploymentTarget' => ['required', 'string', 'regex:/^(cluster|node):.+$/'],
            'build_pack' => ['required', Rule::in(array_column(NodeWorkloadSourceType::gitBuildPackOptions(withCompose: true), 'value'))],
            'base_directory' => ['nullable', 'string', 'max:512', 'regex:/^\/?[A-Za-z0-9._\/-]*$/', 'not_regex:/(^|\/)\.\.(\/|$)/'],
            'dockerfileLocation' => ['nullable', 'string', 'max:512', 'regex:/^\/?[A-Za-z0-9._\/-]+$/', 'not_regex:/(^|\/)\.\.(\/|$)/'],
            'publishDirectory' => ['nullable', 'string', 'max:512', 'regex:/^\/?[A-Za-z0-9._\/-]*$/', 'not_regex:/(^|\/)\.\.(\/|$)/'],
            'composeLocation' => ['nullable', 'string', 'max:512', 'regex:/^\/?[A-Za-z0-9._\/-]+$/', 'not_regex:/(^|\/)\.\.(\/|$)/'],
            'stackPlacement' => ['required', Rule::in(['one', 'spread'])],
        ];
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
        [$targetType, $targetUuid] = explode(':', $this->deploymentTarget, 2);
        [$cluster, $targetNode] = DockerImage::resolveClusterTarget($project, $targetType, $targetUuid);

        try {
            $created = CreateClusterGitApplication::run($project, $environment, $cluster, $targetNode, $this->build_pack, $repository, $branch, auth()->user(), $credential, [
                'base_directory' => $this->base_directory,
                'dockerfile_location' => $this->dockerfileLocation,
                'publish_directory' => $this->publishDirectory,
                'compose_location' => $this->composeLocation,
                'spread' => $this->stackPlacement === 'spread',
            ]);
        } catch (AuthorizationException $exception) {
            throw $exception;
        } catch (Throwable $exception) {
            $this->addError($errorField, $exception->getMessage());

            return null;
        }
        if ($created instanceof NodeStack) {
            return redirectRoute($this, 'project.cluster-stack.show', [
                'environment_uuid' => $environment->uuid,
                'project_uuid' => $project->uuid,
                'stack_uuid' => $created->uuid,
            ]);
        }
        $workload = $created;

        // Like v4 applications: creating does not deploy. The user deploys from the application page.
        return redirectRoute($this, 'project.cluster-application.show', [
            'environment_uuid' => $environment->uuid,
            'project_uuid' => $project->uuid,
            'workload_uuid' => $workload->uuid,
        ]);
    }
}
