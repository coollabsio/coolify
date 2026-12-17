<?php

namespace App\Livewire\Project\Resource;

use App\Actions\Node\CreateClusterDatabaseWorkload;
use App\Actions\Node\CreateClusterStack;
use App\Enums\NodeDatabaseType;
use App\Livewire\Project\New\DockerImage;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Service;
use App\Rules\DockerImageFormat;
use App\Services\Dns\ResourceDnsRecords;
use App\Services\NodeStack\NodeStackCompose;
use App\Services\TemplateFingerprint;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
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

    /**
     * The cluster target of a pending database or stack: created after the page shows its loading state, like v4.
     *
     * @var array{by: string, target: string, spread: bool}|null
     */
    #[Locked]
    public ?array $pendingClusterTarget = null;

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

    private const CHOSEN_CREATION_SESSION_KEY = 'resource_creation_chosen';

    /**
     * Remember the resource that the user chose on the select page or in the global search.
     *
     * @param  array<string, mixed>  $parameters  The route parameters and the query of the create page.
     */
    public static function rememberChosenCreation(array $parameters): void
    {
        session([self::CHOSEN_CREATION_SESSION_KEY => self::creationKey($parameters)]);
    }

    /**
     * @param  array<string, mixed>  $parameters
     * @return array<string, string>
     */
    private static function creationKey(array $parameters): array
    {
        return collect(['project_uuid', 'environment_uuid', 'type', 'destination', 'database_image', 'cluster', 'server', 'placement'])
            ->mapWithKeys(fn (string $key): array => [$key => (string) data_get($parameters, $key)])
            ->all();
    }

    public function mount()
    {
        $type = str(request()->query('type'));
        $destination_uuid = request()->query('destination');
        $database_image = request()->query('database_image');
        $chosenCreation = session()->pull(self::CHOSEN_CREATION_SESSION_KEY);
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
        $databaseType = NodeDatabaseType::tryFrom($type->value());
        if ($databaseType !== null && nodesEnabled() && (request()->filled('cluster') || request()->filled('server'))) {
            // PostgreSQL picks its image first, like on a Docker server.
            if ($databaseType === NodeDatabaseType::POSTGRESQL && ! $database_image) {
                $this->type = $type->value();

                return;
            }
            $this->authorize('create', [NodeWorkload::class, $environment]);
            Validator::make(['image' => $database_image], ['image' => ['nullable', 'string', 'max:255', new DockerImageFormat]])->validate();
            $this->deferClusterCreate($type->value(), $environment, $database_image, $chosenCreation);

            return;
        }
        if ($type->startsWith('one-click-service-') && nodesEnabled() && (request()->filled('cluster') || request()->filled('server'))) {
            $this->authorize('create', [NodeStack::class, $environment]);
            $templates = get_service_templates();
            $template = resolve_service_template_key($type->after('one-click-service-')->value(), $templates);
            abort_if(NodeStackCompose::templateCompose((string) $template, $templates) === null, 404);
            $this->deferClusterCreate($type->value(), $environment, null, $chosenCreation);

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
                $this->createOnLoad = $chosenCreation === self::creationKey([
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

    /** Keeps the cluster target from the query for createResource(), which runs after the loading state shows. */
    private function deferClusterCreate(string $type, $environment, ?string $databaseImage, mixed $chosenCreation): void
    {
        $this->pendingType = $type;
        $this->createOnLoad = $chosenCreation === self::creationKey([
            ...request()->query(),
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $environment->uuid,
        ]);
        $this->environment = $environment;
        $this->databaseImage = $databaseImage;
        $this->pendingClusterTarget = request()->filled('server')
            ? ['by' => 'node', 'target' => (string) request()->query('server'), 'spread' => false]
            : ['by' => 'cluster', 'target' => (string) request()->query('cluster'), 'spread' => request()->query('placement') === 'spread'];
        // An unknown or foreign target fails on the page load, not after the loading state.
        DockerImage::resolveClusterTarget($this->project, $this->pendingClusterTarget['by'], $this->pendingClusterTarget['target']);
    }

    /** Creates the pending database or stack on its cluster, then opens it. A failure shows its reason above the picker. */
    private function createOnCluster()
    {
        $type = str($this->pendingType);
        $project = $this->project;
        $environment = $this->environment;
        $target = $this->pendingClusterTarget;
        $this->pendingType = null;
        $this->pendingClusterTarget = null;
        $this->createOnLoad = false;
        abort_unless((int) $environment->project_id === (int) $project->id, 403);
        [$cluster, $targetNode] = DockerImage::resolveClusterTarget($project, $target['by'], $target['target']);
        $databaseType = NodeDatabaseType::tryFrom($type->value());
        if ($databaseType !== null) {
            $this->authorize('create', [NodeWorkload::class, $environment]);
            try {
                $workload = CreateClusterDatabaseWorkload::run($project, $environment, $cluster, $databaseType, auth()->user(), $targetNode, $this->databaseImage);
            } catch (\RuntimeException $exception) {
                $this->clusterErrorTitle = 'The database could not be created';
                $this->clusterError = $exception->getMessage();

                return;
            }

            return redirect()->route('project.cluster-application.show', [
                'project_uuid' => $project->uuid,
                'environment_uuid' => $environment->uuid,
                'workload_uuid' => $workload->uuid,
            ]);
        }
        $this->authorize('create', [NodeStack::class, $environment]);
        $templates = get_service_templates();
        $template = resolve_service_template_key($type->after('one-click-service-')->value(), $templates);
        $compose = NodeStackCompose::templateCompose((string) $template, $templates);
        abort_if($compose === null, 404);
        try {
            $stack = CreateClusterStack::run($project, $environment, $cluster, $compose, auth()->user(), $targetNode, template: $template, spread: $targetNode === null && $target['spread']);
        } catch (\RuntimeException|ValidationException $exception) {
            $this->clusterErrorTitle = 'The stack could not be created';
            $this->clusterError = $exception->getMessage();

            return;
        }

        return redirect()->route('project.cluster-stack.show', [
            'project_uuid' => $project->uuid,
            'environment_uuid' => $environment->uuid,
            'stack_uuid' => $stack->uuid,
        ]);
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
        $type = str($this->pendingType);
        $project = $this->project;
        $environment = $this->environment;
        $destination = $this->destination;
        $this->authorize('createAnyResource', [$environment]);
        abort_unless((int) $environment->project_id === (int) $project->id, 403);
        abort_unless((int) $destination->server->team_id === (int) $project->team_id, 403);
        abort_unless($destination->server->canHostResources(), 403);
        $this->authorize('placeResource', $destination->server);
        $this->pendingType = null;
        $this->createOnLoad = false;

        if (in_array($type, DATABASE_TYPES)) {
            if ($type->value() === 'postgresql') {
                $database = create_standalone_postgresql(
                    environmentId: $environment->id,
                    destination: $destination,
                    databaseImage: $this->databaseImage
                );
            } elseif ($type->value() === 'redis') {
                $database = create_standalone_redis($environment->id, $destination, ['image' => $this->databaseImage]);
            } elseif ($type->value() === 'mongodb') {
                $database = create_standalone_mongodb($environment->id, $destination);
            } elseif ($type->value() === 'mysql') {
                $database = create_standalone_mysql($environment->id, $destination);
            } elseif ($type->value() === 'mariadb') {
                $database = create_standalone_mariadb($environment->id, $destination);
            } elseif ($type->value() === 'keydb') {
                $database = create_standalone_keydb($environment->id, $destination);
            } elseif ($type->value() === 'dragonfly') {
                $database = create_standalone_dragonfly($environment->id, $destination);
            } elseif ($type->value() === 'clickhouse') {
                $database = create_standalone_clickhouse($environment->id, $destination);
            } elseif ($type->value() === 'influxdb') {
                $database = create_standalone_influxdb($environment->id, $destination);
            } elseif ($type->value() === 'sqlite') {
                $database = create_standalone_sqlite($environment->id, $destination);
            }

            return redirect()->route('project.database.configuration', [
                'project_uuid' => $project->uuid,
                'environment_uuid' => $environment->uuid,
                'database_uuid' => $database->uuid,
            ]);
        }

        $services = get_service_templates();
        $oneClickServiceName = resolve_service_template_key($type->after('one-click-service-')->value(), $services);
        $oneClickService = data_get($services, "$oneClickServiceName.compose");
        $oneClickDotEnvs = data_get($services, "$oneClickServiceName.envs", null);
        if ($oneClickDotEnvs) {
            $oneClickDotEnvs = str(base64_decode($oneClickDotEnvs))->split('/\r\n|\r|\n/')->filter(function ($value) {
                return ! empty($value);
            });
        }
        if (! $oneClickService) {
            return redirect()->route('dashboard');
        }
        $service_payload = [
            'docker_compose_raw' => base64_decode($oneClickService),
            'environment_id' => $environment->id,
            'service_type' => $oneClickServiceName,
            'template_reference_hash' => TemplateFingerprint::forTemplate(data_get($services, $oneClickServiceName, [])),
            'server_id' => $destination->server_id,
            'destination_id' => $destination->id,
            'destination_type' => $destination->getMorphClass(),
        ];
        if (in_array($oneClickServiceName, NEEDS_TO_CONNECT_TO_PREDEFINED_NETWORK)) {
            data_set($service_payload, 'connect_to_docker_network', true);
        }
        $service = new Service($service_payload);
        $service->save();
        $service->name = "$oneClickServiceName-".$service->uuid;
        $service->save();
        if ($oneClickDotEnvs?->count() > 0) {
            $oneClickDotEnvs->each(function ($value) use ($service) {
                $key = str()->before($value, '=');
                $value = str(str()->after($value, '='));
                if ($value) {
                    $service->environment_variables()->updateOrCreate(['key' => $key], [
                        'value' => $value,
                        'resourceable_id' => $service->id,
                        'resourceable_type' => $service->getMorphClass(),
                        'is_preview' => false,
                    ]);
                }
            });
        }
        $service->parse(isNew: true);
        app(ResourceDnsRecords::class)->queueAutomaticRecords($service, []);

        // Apply service-specific application prerequisites
        applyServiceApplicationPrerequisites($service);

        return redirect()->route('project.service.configuration', [
            'service_uuid' => $service->uuid,
            'environment_uuid' => $environment->uuid,
            'project_uuid' => $project->uuid,
        ]);
    }

    public function render()
    {
        return view('livewire.project.resource.create', $this->pendingResource());
    }

    /**
     * @return array{pendingName: ?string, pendingLogo: ?string}
     */
    private function pendingResource(): array
    {
        if (! $this->pendingType) {
            return ['pendingName' => null, 'pendingLogo' => null];
        }
        $type = str($this->pendingType);
        if (in_array($type->value(), DATABASE_TYPES, true)) {
            return ['pendingName' => $type->headline()->value(), 'pendingLogo' => null];
        }
        $services = get_service_templates();
        $key = resolve_service_template_key($type->after('one-click-service-')->value(), $services);

        return [
            'pendingName' => str($key)->headline()->value(),
            'pendingLogo' => service_logo_urls(data_get($services, "$key.logo"))['logo'],
        ];
    }
}
