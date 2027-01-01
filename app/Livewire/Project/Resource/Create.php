<?php

namespace App\Livewire\Project\Resource;

use App\Actions\Project\NewResource\CreateClusterResource;
use App\Actions\Project\NewResource\CreatePendingResource;
use App\Enums\NodeDatabaseType;
use App\Rules\DockerImageFormat;
use App\Support\ClusterTargets;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Validator;
use Livewire\Attributes\Locked;
use Livewire\Component;

class Create extends Component
{
    use AuthorizesRequests;

    public $type;

    #[Locked]
    public $project;

    #[Locked]
    public ?string $pendingType = null;

    #[Locked]
    public $environment = null;

    #[Locked]
    public $destination = null;

    #[Locked]
    public ?string $databaseImage = null;

    /** The cluster target (`cluster:<uuid>` or `node:<uuid>`) of a pending database or stack: created after the page shows its loading state, like v4. */
    #[Locked]
    public ?string $pendingClusterTarget = null;

    #[Locked]
    public bool $pendingClusterSpread = false;

    /** Why a database or a stack from a one-click service could not be created on a cluster. */
    #[Locked]
    public ?string $clusterError = null;

    #[Locked]
    public string $clusterErrorTitle = '';

    /**
     * The user chose this resource on a Coolify page, so the page creates it as soon as it loads.
     * Any other link to this page only shows the resource and waits for the user to confirm it.
     */
    #[Locked]
    public bool $createOnLoad = false;

    public function mount()
    {
        $type = str(request()->query('type'));
        $destination_uuid = request()->query('destination');
        $database_image = request()->query('database_image');
        $chosenCreation = session()->pull(CreatePendingResource::CHOSEN_CREATION_SESSION_KEY);
        if (filled($database_image) && Validator::make(['database_image' => $database_image], ['database_image' => new DockerImageFormat])->fails()) {
            abort(422, 'The database image format is invalid.');
        }

        $project = currentTeam()->load(['projects'])->projects->where('uuid', request()->route('project_uuid'))->first();
        if (! $project) {
            return redirect()->route('dashboard');
        }
        $this->project = $project;
        $environment = $project->load(['environments'])->environments->where('uuid', request()->route('environment_uuid'))->first();
        if (! $environment) {
            return redirect()->route('dashboard');
        }
        $this->authorize('createAnyResource', [$environment]);
        if ($type->value() === 'docker-image' && (request()->filled('cluster') || request()->filled('server'))) {
            $this->type = $type->value();

            return;
        }
        $clusterGitPages = ['public' => 'cluster-git-repository', 'private-gh-app' => 'cluster-private-gh-app', 'private-gitlab-app' => 'cluster-private-gitlab-app', 'private-gitea-app' => 'cluster-private-gitea-app', 'private-deploy-key' => 'cluster-private-deploy-key', 'dockerfile' => 'cluster-dockerfile'];
        if (isset($clusterGitPages[$type->value()]) && nodesEnabled() && (request()->filled('cluster') || request()->filled('server'))) {
            $this->type = $clusterGitPages[$type->value()];

            return;
        }
        if (nodesEnabled() && (request()->filled('cluster') || request()->filled('server')) && (NodeDatabaseType::tryFrom($type->value()) !== null || $type->startsWith('one-click-service-'))) {
            $target = ClusterTargets::valueFromQuery(request()->query());
            // PostgreSQL picks its image first, like on a Docker server.
            if (! CreateClusterResource::canCreate($type->value(), $project, $environment, $target, $database_image)) {
                $this->type = $type->value();

                return;
            }
            $this->pendingType = $type->value();
            $this->createOnLoad = $chosenCreation === CreatePendingResource::creationKey([
                ...request()->query(),
                'project_uuid' => $project->uuid,
                'environment_uuid' => $environment->uuid,
            ]);
            $this->environment = $environment;
            $this->databaseImage = $database_image;
            $this->pendingClusterTarget = $target;
            $this->pendingClusterSpread = str_starts_with($target, 'cluster:') && request()->query('placement') === 'spread';

            return;
        }
        if (isset($type) && isset($destination_uuid)) {
            $destination = find_resource_destination_for_current_team($destination_uuid);
            if (! $destination) {
                return redirect()->route('dashboard');
            }

            $isDatabase = in_array($type, DATABASE_TYPES);
            // PostgreSQL and Redis (Redis or Valkey) require database_image to be explicitly set
            // If not provided, fall through to Select component for image selection
            if ($isDatabase && in_array($type->value(), ['postgresql', 'redis'], true) && ! $database_image) {
                $this->type = $type->value();

                return;
            }
            $isOneClickService = false;
            if (! $isDatabase && $type->startsWith('one-click-service-')) {
                $services = get_service_templates();
                $oneClickServiceName = resolve_service_template_key($type->after('one-click-service-')->value(), $services);
                $isOneClickService = filled(data_get($services, "$oneClickServiceName.compose"));
            }
            if ($isDatabase || $isOneClickService) {
                $this->pendingType = $type->value();
                $this->environment = $environment;
                $this->destination = $destination;
                $this->databaseImage = $database_image;
                $this->createOnLoad = $chosenCreation === CreatePendingResource::creationKey([
                    'project_uuid' => $project->uuid,
                    'environment_uuid' => $environment->uuid,
                    'type' => $type->value(),
                    'destination' => $destination_uuid,
                    'database_image' => $database_image,
                ]);

                return;
            }
            $this->type = $type->value();
        }
    }

    /** Creates the pending database or stack on its cluster, then opens it. A failure shows its reason above the picker. */
    private function createOnCluster()
    {
        $type = $this->pendingType;
        $target = $this->pendingClusterTarget;
        $this->pendingType = null;
        $this->pendingClusterTarget = null;
        $this->createOnLoad = false;
        ['created' => $created, 'error' => $error] = CreateClusterResource::run($type, $this->project, $this->environment, $target, $this->pendingClusterSpread, $this->databaseImage, auth()->user());
        if ($error !== null) {
            $this->clusterErrorTitle = $error['title'];
            $this->clusterError = $error['message'];

            return;
        }

        return redirect()->route(...CreateClusterResource::createdRoute($this->project, $this->environment, $created));
    }

    /**
     * Runs when the page loads. It creates only a resource that the user chose on a Coolify page.
     */
    public function createChosenResource()
    {
        if (! $this->createOnLoad) {
            return null;
        }

        return $this->createResource();
    }

    public function createResource()
    {
        if (! $this->pendingType) {
            return;
        }
        if ($this->pendingClusterTarget !== null) {
            return $this->createOnCluster();
        }
        $action = CreatePendingResource::make();
        $action->authorizeCreation($this->project, $this->environment, $this->destination);
        $pendingType = $this->pendingType;
        $this->pendingType = null;
        $this->createOnLoad = false;

        return redirect($action->create($pendingType, $this->project, $this->environment, $this->destination, $this->databaseImage));
    }

    public function render()
    {
        return view('livewire.project.resource.create', CreatePendingResource::describe($this->pendingType));
    }
}
