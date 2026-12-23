<?php

namespace App\Livewire\Project\New;

use App\Actions\Node\CreateClusterDockerImageWorkload;
use App\Actions\Project\NewResource\CreateDockerImageApplication;
use App\Models\Application;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeWorkload;
use App\Models\Project;
use App\Support\ValidationPatterns;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Gate;
use Livewire\Component;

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
        $clusterUuid = nodesEnabled() ? ($this->query['cluster'] ?? null) : null;
        $nodeUuid = nodesEnabled() ? ($this->query['server'] ?? null) : null;
        $destinationUuid = $this->query['destination'] ?? null;
        $this->deploymentTarget = is_string($nodeUuid) && $nodeUuid !== ''
            ? 'node:'.$nodeUuid
            : (is_string($clusterUuid) && $clusterUuid !== ''
                ? 'cluster:'.$clusterUuid
                : (is_string($destinationUuid) && $destinationUuid !== '' ? 'destination:'.$destinationUuid : ''));

        $this->deploymentTargets = self::clusterDeploymentTargets();

        if (is_string($destinationUuid) && $destinationUuid !== '') {
            $destination = find_resource_destination_for_current_team($destinationUuid);
            if ($destination !== null) {
                $this->deploymentTargets[] = [
                    'value' => 'destination:'.$destination->uuid,
                    'label' => $destination->server->name.' · Docker server',
                    'disabled' => false,
                ];
            }
        }
    }

    /**
     * Cluster targets for a new cluster application: automatic placement in a cluster, or one
     * of its servers.
     *
     * @return array<int, array{value: string, label: string, description?: ?string, disabled: bool}>
     */
    public static function clusterDeploymentTargets(): array
    {
        return ! nodesEnabled() ? [] : NodeCluster::query()
            ->where('team_id', currentTeam()->id)
            ->with(['nodes' => fn ($query) => $query
                ->where('is_usable', true)
                ->whereIn('role', ['worker', 'controller-worker'])
                ->onDeployableClusterNetwork()
                ->orderBy('name')])
            ->orderBy('name')
            ->get()
            ->flatMap(function (NodeCluster $cluster): array {
                // Only the servers where the user may place resources, as for Docker servers.
                $cluster->setRelation('nodes', $cluster->nodes->filter(fn (Node $node): bool => Gate::allows('placeResource', $node))->values());
                $cluster->available_nodes_count = $cluster->nodes->count();
                if ($cluster->available_nodes_count === 0 && ! $cluster->nodes()->get()->contains(fn (Node $node): bool => Gate::allows('placeResource', $node))) {
                    return [];
                }
                $ready = $cluster->acceptsNewResources() && $cluster->available_nodes_count > 0;

                $targets = [[
                    'value' => 'cluster:'.$cluster->uuid,
                    'label' => $cluster->name.' · Automatic placement · '.($ready
                        ? $cluster->available_nodes_count.' available '.str('server')->plural($cluster->available_nodes_count)
                        : 'not ready'),
                    'description' => $ready ? ($cluster->nodes->map(fn (Node $node): ?string => $node->cpuArchitecture())->filter()->unique()->sort()->implode(', ') ?: null) : null,
                    'disabled' => ! $ready,
                ]];
                if ($ready) {
                    foreach ($cluster->nodes as $node) {
                        $targets[] = [
                            'value' => 'node:'.$node->uuid,
                            'label' => $cluster->name.' · Server: '.$node->name,
                            // Placement checks the CPU architecture of the image (decision 0020).
                            'description' => $node->cpuArchitecture(),
                            'disabled' => false,
                        ];
                    }
                }

                return $targets;
            })
            ->values()
            ->all();
    }

    /**
     * The cluster and optional server of a `cluster:` or `node:` target, owned by the project team.
     *
     * @return array{0: NodeCluster, 1: ?Node}
     */
    public static function resolveClusterTarget(Project $project, string $targetType, string $targetUuid): array
    {
        $targetNode = $targetType === 'node'
            ? Node::query()
                ->where('team_id', $project->team_id)
                ->where('uuid', $targetUuid)
                ->whereNotNull('node_cluster_id')
                ->firstOrFail()
            : null;
        $cluster = $targetNode?->cluster ?? NodeCluster::query()
            ->where('team_id', $project->team_id)
            ->where('uuid', $targetUuid)
            ->firstOrFail();

        return [$cluster, $targetNode];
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
            [$cluster, $targetNode] = self::resolveClusterTarget($project, $targetType, $targetUuid);
            $created = CreateClusterDockerImageWorkload::run(
                $project,
                $environment,
                $cluster,
                CreateDockerImageApplication::imageReference($this->imageName, $this->imageTag, $this->imageSha256),
                auth()->user(),
                $targetNode,
                $this->name,
            );

            // Like v4 applications: creating does not deploy. The user deploys from the application page.
            return redirectRoute($this, 'project.cluster-application.show', [
                'environment_uuid' => $environment->uuid,
                'project_uuid' => $project->uuid,
                'workload_uuid' => $created['workload']->uuid,
            ]);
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
