<?php

namespace App\Livewire\Project\New;

use App\Actions\Project\NewResource\PersistNewApplication;
use App\Actions\Project\NewResource\ResolveGitRepository;
use App\Models\Application;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Rules\ValidGitBranch;
use App\Rules\ValidGitRepositoryUrl;
use App\Support\ValidationPatterns;
use App\Traits\HasRepositoryDetection;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Gate;
use Livewire\Component;

class GithubPrivateRepositoryDeployKey extends Component
{
    use AuthorizesRequests;
    use HasRepositoryDetection;

    public $current_step = 'private_keys';

    public $parameters;

    public $query;

    public $private_keys = [];

    public int $private_key_id;

    public int $port = 3000;

    public string $type;

    public bool $is_static = false;

    public ?string $publish_directory = null;

    public ?string $base_directory = '/';

    // In case of docker compose
    public ?string $docker_compose_location = '/docker-compose.yaml';
    // End of docker compose

    public string $repository_url;

    public string $branch;

    public $build_pack = 'railpack';

    public bool $show_is_static = true;

    private GithubApp|GitlabApp|GiteaApp|string $git_source = 'other';

    private ?string $git_host = null;

    private ?string $git_repository = null;

    protected function rules()
    {
        return [
            'repository_url' => ['required', 'string', new ValidGitRepositoryUrl],
            'branch' => ['required', 'string', new ValidGitBranch],
            'port' => ValidationPatterns::newGitApplicationRules()['port'],
            'is_static' => 'required|boolean',
            'publish_directory' => ValidationPatterns::directoryPathRules(),
            'build_pack' => ValidationPatterns::newGitApplicationRules()['build_pack'],
            'base_directory' => ValidationPatterns::directoryPathRules(),
            'docker_compose_location' => ValidationPatterns::filePathRules(),
        ];
    }

    protected $validationAttributes = [
        'repository_url' => 'Repository',
        'branch' => 'Branch',
        'port' => 'Port',
        'is_static' => 'Is static',
        'publish_directory' => 'Publish directory',
        'build_pack' => 'Build pack',
        'base_directory' => 'Base directory',
    ];

    public function mount()
    {
        if (isDev()) {
            $this->repository_url = 'https://github.com/coollabsio/coolify-examples/tree/main';
        }
        $this->parameters = get_route_parameters();
        $this->query = request()->query();
        if (! Gate::allows('useTeamCredentials')) {
            $this->private_keys = [];
        } else {
            $this->private_keys = PrivateKey::where('team_id', currentTeam()->id)
                ->when(! isDev(), fn ($query) => $query->where('id', '!=', 0))
                ->get()
                ->filter(fn (PrivateKey $key): bool => Gate::allows('useAsDeployKey', $key))
                ->values();
        }
    }

    public function updatedBuildPack()
    {
        if ($this->build_pack === 'nixpacks' || $this->build_pack === 'railpack') {
            $this->show_is_static = true;
            if (! $this->is_static) {
                $this->port = 3000;
            }
        } elseif ($this->build_pack === 'static') {
            $this->show_is_static = false;
            $this->is_static = false;
            $this->port = 80;
        } else {
            $this->show_is_static = false;
            $this->is_static = false;
        }
    }

    public function instantSave()
    {
        if ($this->is_static) {
            $this->port = 80;
            $this->publish_directory = '/dist';
        } else {
            $this->port = 3000;
            $this->publish_directory = null;
        }
    }

    public function setPrivateKey($private_key_id)
    {
        $project = Project::ownedByCurrentTeam()->where('uuid', $this->parameters['project_uuid'])->firstOrFail();
        $environment = $project->environments()->where('uuid', $this->parameters['environment_uuid'])->firstOrFail();
        $this->authorize('create', [Application::class, $environment]);

        // The key column is an integer: PostgreSQL rejects another value with a query error (500), not a miss.
        $privateKey = $this->authorizedPrivateKey(filter_var($private_key_id, FILTER_VALIDATE_INT, FILTER_NULL_ON_FAILURE));
        $this->private_key_id = $privateKey->id;
        $this->current_step = 'repository';
    }

    /**
     * The deploy key of the current team, when the user can use it. The access of the user can change after the
     * key was selected, so each use checks it again.
     */
    private function authorizedPrivateKey(?int $privateKeyId): PrivateKey
    {
        $this->authorize('useTeamCredentials');
        $privateKey = PrivateKey::ownedByCurrentTeam()->findOrFail($privateKeyId);
        $this->authorize('useAsDeployKey', $privateKey);

        return $privateKey;
    }

    protected function applicationForDetection(): Application
    {
        $this->get_git_source();

        return $this->unsavedApplicationForDetection(
            $this->git_repository,
            $this->branch ?? 'main',
            $this->git_source instanceof GithubApp || $this->git_source instanceof GitlabApp || $this->git_source instanceof GiteaApp ? $this->git_source : null,
            $this->authorizedPrivateKey($this->private_key_id ?? null),
        );
    }

    public function submit()
    {
        if ($this->usesConfigFile()) {
            $this->previewConfigFile();

            return;
        }
        $privateKey = PrivateKey::ownedByCurrentTeam()->findOrFail($this->private_key_id);

        $this->base_directory = ValidationPatterns::normalizeDirectoryPath($this->base_directory);
        $this->publish_directory = filled($this->publish_directory) ? ValidationPatterns::normalizeDirectoryPath($this->publish_directory) : null;

        $this->validate();
        try {
            $destination_uuid = $this->query['destination'] ?? null;
            $destination = find_resource_destination_for_current_team($destination_uuid);
            if (! $destination) {
                throw new \Exception('Destination not found.');
            }
            $destination_class = $destination->getMorphClass();

            $this->get_git_source();

            // Note: git_repository has already been validated and transformed in get_git_source()
            // It may now be in SSH format (git@host:repo.git) which is valid for deploy keys

            $project = Project::ownedByCurrentTeam()->where('uuid', $this->parameters['project_uuid'])->firstOrFail();
            $environment = $project->environments()->where('uuid', $this->parameters['environment_uuid'])->firstOrFail();
            $this->authorize('create', [Application::class, $environment]);
            $this->authorize('useTeamCredentials');
            $this->authorize('useAsDeployKey', $privateKey);
            if ($this->git_source === 'other') {
                $application_init = [
                    'name' => generate_random_name(),
                    'git_repository' => $this->git_repository,
                    'git_branch' => $this->branch,
                    'build_pack' => $this->build_pack,
                    'ports_exposes' => $this->port,
                    'publish_directory' => $this->publish_directory,
                    'environment_id' => $environment->id,
                    'destination_id' => $destination->id,
                    'destination_type' => $destination_class,
                    'private_key_id' => $privateKey->id,
                    'base_directory' => $this->base_directory,
                ];
            } else {
                $application_init = [
                    'name' => generate_random_name(),
                    'git_repository' => $this->git_repository,
                    'git_branch' => $this->branch,
                    'build_pack' => $this->build_pack,
                    'ports_exposes' => $this->port,
                    'publish_directory' => $this->publish_directory,
                    'environment_id' => $environment->id,
                    'destination_id' => $destination->id,
                    'destination_type' => $destination_class,
                    'private_key_id' => $privateKey->id,
                    'source_id' => $this->git_source->id,
                    'source_type' => $this->git_source->getMorphClass(),
                    'base_directory' => $this->base_directory,
                ];
            }
            if ($this->build_pack === 'dockerfile' || $this->build_pack === 'dockerimage') {
                $application_init['health_check_enabled'] = false;
            }
            if ($this->build_pack === 'dockerfile' && $dockerfileLocation = $this->selectedDockerfileLocation()) {
                $application_init['dockerfile_location'] = $dockerfileLocation;
            }
            if ($this->build_pack === 'dockercompose') {
                $application_init['docker_compose_location'] = $this->docker_compose_location;
            }
            $application = PersistNewApplication::run(
                $application_init,
                $destination->server,
                $this->is_static,
                fn (Application $application): string => generate_random_name($application->uuid),
            );

            $this->importDetectedEnvironmentVariables($application);

            return redirect()->route('project.application.configuration', [
                'application_uuid' => $application->uuid,
                'environment_uuid' => $environment->uuid,
                'project_uuid' => $project->uuid,
            ]);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    private function get_git_source()
    {
        ['git_source' => $this->git_source, 'git_host' => $this->git_host, 'git_repository' => $this->git_repository]
            = ResolveGitRepository::make()->deployKeySource($this->repository_url);
    }
}
