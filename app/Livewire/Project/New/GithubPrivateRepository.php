<?php

namespace App\Livewire\Project\New;

use App\Models\Application;
use App\Models\GithubApp;
use App\Models\Project;
use App\Rules\ValidGitBranch;
use App\Services\Dns\ResourceDnsRecords;
use App\Support\ValidationPatterns;
use App\Traits\HasRepositoryDetection;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Route;
use Livewire\Attributes\Locked;
use Livewire\Component;

class GithubPrivateRepository extends Component
{
    use AuthorizesRequests;
    use HasRepositoryDetection;

    public $current_step = 'github_apps';

    public $github_apps;

    public GithubApp $github_app;

    public $parameters;

    public $currentRoute;

    public $query;

    public $type;

    public int $selected_repository_id;

    #[Locked]
    public int $selected_github_app_id;

    public string $selected_repository_owner;

    public string $selected_repository_repo;

    public string $selected_branch_name = 'main';

    public $repositories;

    public int $total_repositories_count = 0;

    public $branches;

    public int $total_branches_count = 0;

    public int $port = 3000;

    public bool $is_static = false;

    public ?string $publish_directory = null;

    // In case of docker compose
    public ?string $base_directory = '/';

    public ?string $docker_compose_location = '/docker-compose.yaml';
    // End of docker compose

    // Safety limit, same as GithubController::load_repositories(): the GitHub host must not decide how many pages one request loads.
    private const MAX_PAGES = 100;

    protected int $page = 1;

    public $build_pack = 'railpack';

    public bool $show_is_static = true;

    private function getGithubApp(): GithubApp
    {
        $this->authorize('useTeamCredentials');

        return GithubApp::ownedByCurrentTeam()
            ->where('is_public', false)
            ->whereNotNull('app_id')
            ->findOrFail($this->selected_github_app_id);
    }

    public function mount()
    {
        $this->currentRoute = Route::currentRouteName();
        $this->parameters = get_route_parameters();
        $this->query = request()->query();
        $this->repositories = $this->branches = collect();
        $this->github_apps = GithubApp::ownedByCurrentTeam()
            ->where('is_public', false)
            ->whereNotNull('app_id')
            ->get();
    }

    /**
     * Livewire restores the App of the snapshot by its id alone. The session team and the access of the user can
     * change after the selection, so load it again for the current team on each request.
     */
    public function hydrateGithubApp(): void
    {
        if (isset($this->github_app)) {
            $this->github_app = $this->getGithubApp();
        }
    }

    public function updatedSelectedRepositoryId(): void
    {
        $this->loadBranches();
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

    public function loadRepositories(int $github_app_id): void
    {
        $this->repositories = collect();
        $this->branches = collect();
        $this->total_branches_count = 0;
        $this->page = 1;
        $this->selected_github_app_id = $github_app_id;
        $this->github_app = $this->getGithubApp();
        try {
            $token = generateGithubInstallationToken($this->github_app);
            $repositories = loadRepositoryByPage($this->github_app, $token, $this->page);
            $this->total_repositories_count = $repositories['total_count'];
            $this->repositories = $this->repositories->concat(collect($repositories['repositories']));
            while ($this->repositories->count() < $this->total_repositories_count && $this->page < self::MAX_PAGES) {
                $this->page++;
                $repositories = loadRepositoryByPage($this->github_app, $token, $this->page);
                $this->total_repositories_count = $repositories['total_count'];
                if (empty($repositories['repositories'])) {
                    break; // No more repositories to load
                }
                $this->repositories = $this->repositories->concat(collect($repositories['repositories']));
            }
        } catch (\Throwable $e) {
            $this->repositories = collect();
            handleError($e, $this);

            return;
        }
        $this->repositories = $this->repositories->sortBy('name');
        if ($this->repositories->count() > 0) {
            $this->selected_repository_id = data_get($this->repositories->first(), 'id');
        }
        $this->current_step = 'repository';
    }

    public function loadBranches()
    {
        $repository = isset($this->github_app, $this->selected_repository_id)
            ? collect($this->repositories)->firstWhere('id', $this->selected_repository_id)
            : null;
        if (! filled(data_get($repository, 'owner.login')) || ! filled(data_get($repository, 'name'))) {
            $this->branches = collect();
            $this->total_branches_count = 0;
            $this->addError('selected_repository_id', 'Select a repository first.');
            $this->dispatch('error', 'Select a repository first.');

            return;
        }
        $this->selected_repository_owner = data_get($repository, 'owner.login');
        $this->selected_repository_repo = data_get($repository, 'name');
        $this->branches = collect();
        $this->page = 1;
        try {
            do {
                $this->loadBranchByPage();
                $this->page++;
            } while ($this->total_branches_count === 100 && $this->page <= self::MAX_PAGES);
        } catch (\Throwable $e) {
            $this->branches = collect();
            $this->total_branches_count = 0;
            handleError($e, $this);

            return;
        }
        $this->branches = sortBranchesByPriority($this->branches);
        $defaultBranch = data_get($repository, 'default_branch', 'main');
        $this->selected_branch_name = $this->branches->contains('name', $defaultBranch)
            ? $defaultBranch
            : data_get($this->branches, '0.name', 'main');

        // The scan runs in its own request, so the branch shows at once and the scan shows its loading state.
        $this->js('$wire.detectRepository()');
    }

    protected function loadBranchByPage(): void
    {
        $token = generateGithubInstallationToken($this->github_app);

        $response = Http::GitHub($this->github_app->api_url, $token)
            ->timeout(20)
            ->retry(3, 200, throw: false)
            ->get("/repos/{$this->selected_repository_owner}/{$this->selected_repository_repo}/branches", [
                'per_page' => 100,
                'page' => $this->page,
            ]);
        $json = $response->json();
        if ($response->status() !== 200) {
            $error = data_get($json, 'message', "HTTP {$response->status()}");

            throw new \RuntimeException("Failed to load branches of {$this->selected_repository_owner}/{$this->selected_repository_repo} with error: ".$error);
        }

        $this->total_branches_count = count($json);
        $this->branches = $this->branches->concat(collect($json));
    }

    protected function applicationForDetection(): Application
    {
        return $this->unsavedApplicationForDetection(
            str($this->selected_repository_owner)->trim()->toString().'/'.str($this->selected_repository_repo)->trim()->toString(),
            $this->selected_branch_name,
            $this->github_app,
        );
    }

    public function submit()
    {
        if ($this->usesConfigFile()) {
            $this->previewConfigFile();

            return;
        }
        try {
            $this->base_directory = ValidationPatterns::normalizeDirectoryPath($this->base_directory);
            $this->publish_directory = filled($this->publish_directory) ? ValidationPatterns::normalizeDirectoryPath($this->publish_directory) : null;

            // Validate git repository parts and branch
            $validator = validator([
                'selected_repository_owner' => $this->selected_repository_owner,
                'selected_repository_repo' => $this->selected_repository_repo,
                'selected_branch_name' => $this->selected_branch_name,
                'docker_compose_location' => $this->docker_compose_location,
                'base_directory' => $this->base_directory,
                'publish_directory' => $this->publish_directory,
            ], [
                'selected_repository_owner' => 'required|string|regex:/^[a-zA-Z0-9\-_]+$/',
                'selected_repository_repo' => 'required|string|regex:/^[a-zA-Z0-9\-_\.]+$/',
                'selected_branch_name' => ['required', 'string', new ValidGitBranch],
                'docker_compose_location' => ValidationPatterns::filePathRules(),
                'base_directory' => ValidationPatterns::directoryPathRules(),
                'publish_directory' => ValidationPatterns::directoryPathRules(),
            ]);

            if ($validator->fails()) {
                throw new \RuntimeException('Invalid repository data: '.$validator->errors()->first());
            }

            $destination_uuid = $this->query['destination'] ?? null;
            $destination = find_resource_destination_for_current_team($destination_uuid);
            if (! $destination) {
                throw new \Exception('Destination not found.');
            }
            $destination_class = $destination->getMorphClass();

            $project = Project::ownedByCurrentTeam()->where('uuid', $this->parameters['project_uuid'])->firstOrFail();
            $environment = $project->environments()->where('uuid', $this->parameters['environment_uuid'])->firstOrFail();
            $this->authorize('create', [Application::class, $environment]);
            $this->authorize('useTeamCredentials');

            $application_init = [
                'name' => generate_application_name($this->selected_repository_owner.'/'.$this->selected_repository_repo, $this->selected_branch_name),
                'repository_project_id' => $this->selected_repository_id,
                'git_repository' => str($this->selected_repository_owner)->trim()->toString().'/'.str($this->selected_repository_repo)->trim()->toString(),
                'git_branch' => str($this->selected_branch_name)->trim()->toString(),
                'build_pack' => $this->build_pack,
                'ports_exposes' => $this->port,
                'publish_directory' => $this->publish_directory,
                'base_directory' => $this->base_directory,
                'environment_id' => $environment->id,
                'destination_id' => $destination->id,
                'destination_type' => $destination_class,
                'source_id' => $this->github_app->id,
                'source_type' => $this->github_app->getMorphClass(),
            ];

            if ($this->build_pack === 'dockerfile' || $this->build_pack === 'dockerimage') {
                $application_init['health_check_enabled'] = false;
            }
            if ($this->build_pack === 'dockerfile' && $dockerfileLocation = $this->selectedDockerfileLocation()) {
                $application_init['dockerfile_location'] = $dockerfileLocation;
            }
            if ($this->build_pack === 'dockercompose') {
                $application_init['docker_compose_location'] = $this->docker_compose_location;
            }

            $application = new Application($application_init);
            $application->save();
            $application->settings->is_static = $this->is_static;
            $application->settings->save();

            $fqdn = generateUrl(server: $destination->server, random: $application->uuid);
            $application->fqdn = $fqdn;

            $application->name = generate_application_name($this->selected_repository_owner.'/'.$this->selected_repository_repo, $this->selected_branch_name, $application->uuid);
            $application->save();
            app(ResourceDnsRecords::class)->queueAutomaticRecords($application, []);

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

    public function instantSave()
    {
        if ($this->is_static) {
            $this->port = 80;
            $this->publish_directory = '/dist';
        } else {
            $this->port = 3000;
            $this->publish_directory = null;
        }
        $this->dispatch('success', 'Application settings updated!');
    }
}
