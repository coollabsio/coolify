<?php

namespace App\Actions\Node;

use App\Actions\Node\Build\CreateClusterGitWorkload;
use App\Enums\AccessLevel;
use App\Enums\NodeGitSourceKind;
use App\Enums\NodeRole;
use App\Enums\NodeWorkloadDesiredState;
use App\Enums\NodeWorkloadSourceType;
use App\Exceptions\NodePlacementDeniedException;
use App\Models\Environment;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeStack;
use App\Models\NodeVolume;
use App\Models\NodeVolumeMount;
use App\Models\NodeWorkload;
use App\Models\Project;
use App\Models\User;
use App\Services\Access\AccessResolver;
use App\Services\NodeStack\NodeStackCompose;
use App\Services\NodeStack\NodeStackComposeMapper;
use App\Services\NodeStack\NodeStackGitSource;
use App\Support\CpuArchitecture;
use App\Support\NodePlacementMemory;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;

/**
 * Creates a stack from a Compose file on one server of a cluster (decision 0023): one stopped
 * cluster application for each Compose service, with its image, command, variables, domains,
 * health check, volumes, and files. Like a v4 service, it starts with Deploy.
 *
 * A Compose file from Git (step 2) keeps its source on the stack. A service with `build:` is a
 * Dockerfile application of the same repository: it has no revision until its first build, and
 * the first one of a cluster starts BuildKit, as for a Git application.
 *
 * With `$spread`, the services spread across the servers of the cluster: each placement unit (the
 * services that share a volume, decision 0024, or one service) goes to the least loaded server
 * that can take it. Without it, every service runs on one server.
 *
 * `$variables` are existing values of the generated variables, which stay: a v4 resource that moves
 * to the cluster keeps its passwords and domains (decision 0041). Without `$withRoutes`, the services
 * get no domains yet.
 */
class CreateClusterStack
{
    use AsAction;

    /** @param  array<string, string>  $variables */
    public function handle(
        Project $project,
        Environment $environment,
        NodeCluster $cluster,
        string $compose,
        User $requestedBy,
        ?Node $targetNode = null,
        ?string $name = null,
        ?string $template = null,
        ?NodeStackGitSource $git = null,
        bool $spread = false,
        array $variables = [],
        bool $withRoutes = true,
    ): NodeStack {
        if ($spread && $targetNode !== null) {
            throw new RuntimeException('Select the cluster, not one server, to spread the stack across the cluster.');
        }
        if ($environment->project_id !== $project->id) {
            throw new RuntimeException('The environment does not belong to this project.');
        }
        if ($cluster->team_id !== $project->team_id) {
            throw new RuntimeException('The cluster does not belong to this project team.');
        }
        CreateClusterDockerImageWorkload::ensureMayCreate($requestedBy, $environment, $targetNode);
        if ($git !== null) {
            CreateClusterGitWorkload::ensureSource($project, $git->repository, $git->credential);
        }
        if (! $cluster->acceptsNewResources()) {
            throw new RuntimeException('The cluster network is not ready.');
        }
        $yaml = NodeStackCompose::parse($compose);
        if (NodeStackCompose::mountsContainerSocket($yaml)) {
            NodeStackCompose::ensureMayMountContainerSocket($requestedBy, (int) $project->team_id, 'This stack');
        }
        NodeStackCompose::ensureMayUseAdminIsolation($requestedBy, (int) $project->team_id, $yaml);
        $composeDirectory = $git?->composeDirectory();
        $reason = NodeStackCompose::unavailableReason($yaml, $cluster->supportsUnderscoreNames(), $composeDirectory, $cluster->supportsPublishedPorts(), $cluster->supportsContainerSocket(), $cluster->supportsWorkloadUser(), $cluster->supportsRuntimeOptions(), $cluster->supportsIsolationOptions());
        if ($reason !== null) {
            throw new RuntimeException("This stack is not available on Nodes. {$reason}");
        }
        $name = filled($name) ? trim($name) : ($template ?? ($git !== null ? CreateClusterGitWorkload::defaultName($git->repository) : 'stack'));
        $buildsAreNew = ! $cluster->runsBuilds();
        $architectures = $spread ? null : self::architectures($cluster, $yaml);

        $stack = DB::transaction(function () use ($project, $environment, $cluster, $compose, $yaml, $requestedBy, $targetNode, $name, $template, $git, $composeDirectory, $architectures, $spread, $variables, $withRoutes): NodeStack {
            $node = $spread ? null : CreateClusterDockerImageWorkload::placementNode($cluster, $targetNode, $architectures, $requestedBy);
            NodeCluster::query()->whereKey($cluster->id)->lockForUpdate()->first();
            $stack = NodeStack::query()->create([
                'team_id' => $project->team_id,
                'project_id' => $project->id,
                'environment_id' => $environment->id,
                'node_cluster_id' => $cluster->id,
                'name' => $name,
                'dns_label' => self::uniqueLabel($cluster, $name),
                'template' => $template,
                'compose_raw' => $compose,
                'compose_parsed' => $yaml,
                'compose_mapping_version' => NodeStackComposeMapper::MAPPING_VERSION,
                'variables' => [],
                ...($git === null ? [] : [
                    'git_repository' => $git->repository,
                    'git_branch' => $git->branch,
                    ...NodeGitSourceKind::attributesFor($git->credential),
                    'base_directory' => NodeStackGitSource::repositoryPath($git->baseDirectory),
                    'compose_location' => '/'.NodeStackGitSource::repositoryPath($git->composeLocation),
                    'commit_sha' => $git->commitSha,
                ]),
            ]);
            // Fails before any workload exists.
            $stack->deployOrder();

            $variables = self::stackVariables($cluster, $stack, $yaml, $compose, $variables);
            $stack->update(['variables' => $variables]);

            $services = NodeStackComposeMapper::services($yaml, $variables, $composeDirectory);
            $conflict = self::portConflict($cluster, array_column($services, 'published_ports', 'service'));
            if ($conflict !== null) {
                throw new RuntimeException("This stack is not available on Nodes. {$conflict}");
            }
            $placements = $node === null ? self::spreadPlacements($cluster, $services, $requestedBy) : array_fill_keys(array_column($services, 'service'), $node);
            $workloads = [];
            foreach ($services as $service) {
                $workloads[$service['service']] = self::createService($stack, $placements[$service['service']], $withRoutes ? $service : [...$service, 'routes' => []], $requestedBy);
            }
            self::createStackVolumes($stack, NodeStackComposeMapper::stackMounts($services), $workloads);
            foreach (collect($placements)->unique('id') as $placed) {
                EnsureNodeWorkloadDnsNames::run($placed);
            }

            return $stack->refresh();
        });
        // The next network revision starts BuildKit on the builder Nodes.
        if ($buildsAreNew && $cluster->runsBuilds()) {
            QueueNodeClusterNetworkRevision::run($cluster);
        }

        return $stack;
    }

    /**
     * The CPU architectures that every service of the stack can run on, because all services run on one
     * Node (decision 0020): those of each image, and those of the builders for a service with `build`.
     * An image with a variable in its name is resolved later and is not counted.
     *
     * @param  array<string, mixed>  $yaml
     * @return list<string>|null
     */
    public static function architectures(NodeCluster $cluster, array $yaml): ?array
    {
        return CpuArchitecture::common(collect($yaml['services'] ?? [])
            ->filter(fn ($service): bool => is_array($service))
            ->map(fn (array $service): ?array => isset($service['build'])
                ? $cluster->builderArchitectures()
                : (is_string($service['image'] ?? null) && ! str_contains($service['image'], '$') ? ReadImageArchitectures::run($service['image']) : null)));
    }

    /**
     * The server of each service when the stack spreads across the cluster. A placement unit is
     * the services that share a volume (decision 0024), or one service. Each unit goes to the
     * server with the most free memory (NodePlacementMemory) that can take it, with the checks of a normal placement:
     * the CPU architectures of the unit, the capacity of the server, and, for a user without
     * team-wide access, a server where the user may place resources. The units of this stack
     * claim memory on their server.
     *
     * @param  list<array{service: string, image: ?string, build: ?array<string, mixed>, stack_volumes: list<array{key: string}>}>  $services  See NodeStackComposeMapper::services().
     * @return array<string, Node> By service.
     */
    public static function spreadPlacements(NodeCluster $cluster, array $services, User $requestedBy): array
    {
        $teamWide = app(AccessResolver::class)->allowsTeamWide($requestedBy, AccessLevel::Write, (int) $cluster->team_id);
        $candidates = $cluster->nodes()
            ->where('is_usable', true)
            ->whereIn('role', [NodeRole::WORKER, NodeRole::CONTROLLER_WORKER])
            ->onDeployableClusterNetwork()
            ->orderBy('id')
            ->get()
            ->filter(fn (Node $node): bool => $teamWide || Gate::forUser($requestedBy)->allows('placeResource', $node))
            ->values();
        $scores = NodePlacementMemory::scores($candidates);
        $placements = [];
        foreach (self::placementUnits($services) as $unit) {
            $architectures = CpuArchitecture::common(array_map(fn (array $service): ?array => $service['build'] !== null
                ? $cluster->builderArchitectures()
                : ReadImageArchitectures::run((string) $service['image']), $unit));
            $node = null;
            $reason = null;
            foreach (NodePlacementMemory::rank($candidates, $scores) as $candidate) {
                try {
                    $node = CreateClusterDockerImageWorkload::placementNode($cluster, $candidate, $architectures);

                    break;
                } catch (RuntimeException|\DomainException $exception) {
                    $reason ??= $exception->getMessage();
                }
            }
            $names = implode(', ', array_column($unit, 'service'));
            if ($node === null) {
                $exception = $reason === null && ! $teamWide ? NodePlacementDeniedException::class : RuntimeException::class;

                throw new $exception((count($unit) > 1 ? "The services {$names} share a volume and must run on one server, but no server can take them." : "No server can take the service {$names}.")
                    .($reason === null ? ($teamWide ? '' : ' You may place resources only on servers where you have write access on a resource.') : " {$reason}"));
            }
            $scores[$node->id]['workloads'] += count($unit);
            if ($scores[$node->id]['free_bytes'] !== null) {
                $scores[$node->id]['free_bytes'] -= count($unit) * NodePlacementMemory::UNSTARTED_WORKLOAD_BYTES;
            }
            foreach ($unit as $service) {
                $placements[$service['service']] = $node;
            }
        }

        return $placements;
    }

    /**
     * The services that must run on one server: each group of services that share a volume,
     * directly or through another service (decision 0024), and each other service alone. In the
     * order of the Compose file.
     *
     * @param  list<array{service: string, stack_volumes: list<array{key: string}>}>  $services
     * @return list<list<array<string, mixed>>>
     */
    public static function placementUnits(array $services): array
    {
        $groupOf = [];
        $byKey = [];
        foreach ($services as $index => $service) {
            $groupOf[$index] = $index;
            foreach ($service['stack_volumes'] as $mount) {
                $byKey[$mount['key']][] = $index;
            }
        }
        $root = function (int $index) use (&$groupOf, &$root): int {
            return $groupOf[$index] === $index ? $index : $groupOf[$index] = $root($groupOf[$index]);
        };
        foreach ($byKey as $indexes) {
            foreach ($indexes as $index) {
                $groupOf[$root($index)] = $root($indexes[0]);
            }
        }
        $units = [];
        foreach ($services as $index => $service) {
            $units[$root($index)][] = $service;
        }

        return array_values($units);
    }

    /**
     * @param  array{service: string, image: ?string, build: ?array{context: string, dockerfile: string, args: array<string, string>, target: ?string}, command: list<string>, environment: array<string, string>, routes: list<array<string, mixed>>, health_check: ?array, restart_policy: string, volumes: list<array{name: string, path: string}>, stack_volumes: list<array{key: string, name: string, path: string, read_only: bool}>, files: list<array<string, mixed>>, depends_on: array<string, string>, notes: list<string>}  $service
     */
    public static function createService(NodeStack $stack, Node $node, array $service, User $requestedBy): NodeWorkload
    {
        $environment = Environment::query()->findOrFail($stack->environment_id);
        $build = $service['build'];
        $workload = NodeWorkload::query()->create([
            'team_id' => $stack->team_id,
            'project_id' => $stack->project_id,
            'environment_id' => $stack->environment_id,
            'node_stack_id' => $stack->id,
            'stack_service' => $service['service'],
            'name' => CreateClusterDockerImageWorkload::uniqueName($environment, Str::limit($stack->name, 100, '').'-'.$service['service']),
            'desired_state' => NodeWorkloadDesiredState::STOPPED,
            'stack_health_check' => $service['health_check'],
            // The stack deploy places the other replicas (decision 0042).
            'replicas' => $service['replicas'] ?? 1,
            'description' => $service['notes'] === [] ? null : mb_substr(implode(' ', array_unique($service['notes'])), 0, 255),
            ...($build === null ? ['source_type' => NodeWorkloadSourceType::IMAGE] : [
                // The first build creates the first revision, with NodeStack::serviceConfiguration().
                'source_type' => NodeWorkloadSourceType::DOCKERFILE,
                'git_repository' => $stack->git_repository,
                'git_branch' => $stack->git_branch,
                ...$stack->only(NodeGitSourceKind::COLUMNS),
                'base_directory' => $build['context'] === '' ? null : $build['context'],
                'dockerfile_location' => $build['dockerfile'],
                'build_target' => $build['target'],
            ]),
        ]);
        if ($build === null) {
            $workload->createRevision((string) $service['image'], NodeStackComposeMapper::revisionConfiguration($service));
        }
        foreach (NodeStackComposeMapper::environmentVariables($service) as $key => $variable) {
            $workload->environment_variables()->create(['key' => $key, ...$variable, 'is_literal' => true, 'is_preview' => false]);
        }
        $workload->nodes()->attach($node);
        // A stack volume takes its path first; createStackVolumes() mounts it.
        $paths = array_fill_keys(array_column($service['stack_volumes'], 'path'), true);
        foreach ($service['volumes'] as $volume) {
            if (isset($paths[$volume['path']])) {
                continue;
            }
            $paths[$volume['path']] = true;
            CreateNodeVolume::run($workload, $volume['name'], $volume['path']);
        }
        if ($service['routes'] !== []) {
            UpdateNodeWorkloadDomains::run($workload, $service['routes'], $requestedBy);
        }
        if ($service['published_ports'] !== []) {
            PublishNodeWorkloadPort::replace(NodeCluster::query()->findOrFail($stack->node_cluster_id), $workload, $service['published_ports']);
        }

        return $workload;
    }

    /**
     * Why the services cannot publish their ports in the cluster (decision 0016), or null: a
     * port that a Node uses, that another application publishes, or that two services publish.
     *
     * @param  array<string, list<array{protocol: string, host_port: int, container_port: int, source_cidrs: list<string>}>>  $portsByService
     * @param  list<int>  $replacedWorkloadIds  The workloads of the stack whose ports these lists replace.
     */
    public static function portConflict(NodeCluster $cluster, array $portsByService, array $replacedWorkloadIds = []): ?string
    {
        $owners = [];
        $reservedPorts = $portsByService === [] ? [] : $cluster->reservedHostPorts();
        foreach ($portsByService as $service => $ports) {
            foreach ($ports as $port) {
                $label = PublishNodeWorkloadPort::label($port);
                $owner = $owners[$port['protocol'].'/'.$port['host_port']] ?? null;
                if ($owner !== null) {
                    return $owner === $service
                        ? "The service {$service} publishes {$label} twice."
                        : "The services {$owner} and {$service} both publish {$label}.";
                }
                $owners[$port['protocol'].'/'.$port['host_port']] = (string) $service;
                $reason = PublishNodeWorkloadPort::unavailableReason($cluster, $port, $replacedWorkloadIds, $reservedPorts);
                if ($reason !== null) {
                    return "The service {$service} publishes {$label}. {$reason}";
                }
            }
        }

        return null;
    }

    /**
     * The generated `SERVICE_*` values of the stack for a Compose file: the existing values stay,
     * and each new one is generated once.
     *
     * @param  array<string, mixed>  $yaml
     * @param  array<string, string>  $existing
     * @return array<string, string>
     */
    public static function stackVariables(NodeCluster $cluster, NodeStack $stack, array $yaml, string $compose, array $existing): array
    {
        $base = $cluster->generatedDomainBase();
        if ($base === null && Str::contains($compose, ['SERVICE_URL_', 'SERVICE_FQDN_'])) {
            throw new RuntimeException('Turn on ingress for a server of the cluster to generate the domains of this stack.');
        }

        return NodeStackComposeMapper::variables($yaml, $existing, $stack->uuid, (string) $base, $cluster->generatedDomainScheme());
    }

    /**
     * Mounts the volumes that services of the stack share (decision 0024): each mount mounts the
     * volume of its key, at its path, read-write or read-only. A key without a volume in
     * `$volumes` gets a new volume of the stack, with a name that no other volume of the stack
     * has. A new volume has no Node until the first deployment of one of its services creates it.
     *
     * @param  list<array{service: string, key: string, name: string, path: string, read_only: bool}>  $mounts  See NodeStackComposeMapper::stackMounts().
     * @param  array<string, NodeWorkload>  $workloads  By service.
     * @param  array<string, NodeVolume>  $volumes  The existing volumes of the stack, by key.
     */
    public static function createStackVolumes(NodeStack $stack, array $mounts, array $workloads, array $volumes = []): void
    {
        $names = NodeVolume::query()->where('node_stack_id', $stack->id)->pluck('name')->flip()->all();
        foreach ($mounts as $mount) {
            if (! isset($volumes[$mount['key']])) {
                $name = $mount['name'];
                for ($suffix = 2; isset($names[$name]); $suffix++) {
                    $name = $mount['name'].'-'.$suffix;
                }
                $names[$name] = true;
                $volumes[$mount['key']] = NodeVolume::query()->create([
                    'team_id' => $stack->team_id,
                    'node_stack_id' => $stack->id,
                    'name' => $name,
                ]);
            }
            NodeVolumeMount::query()->firstOrCreate(
                ['node_volume_id' => $volumes[$mount['key']]->id, 'node_workload_id' => $workloads[$mount['service']]->id],
                ['mount_path' => $mount['path'], 'read_only' => $mount['read_only']],
            );
        }
    }

    /**
     * A DNS label from the stack name that no other stack of the cluster uses: `<label>.coolify.internal`
     * is the search domain of the stack. `default`, `nodes`, and `cluster` are namespaces of other names.
     */
    public static function uniqueLabel(NodeCluster $cluster, string $name): string
    {
        $base = rtrim(Str::limit(Str::slug($name), 50, ''), '-');
        if ($base === '') {
            $base = 'stack';
        }
        $used = NodeStack::query()->withoutGlobalScopes()->where('node_cluster_id', $cluster->id)->pluck('dns_label')->flip();
        $label = $base;
        for ($suffix = 2; $used->has($label) || in_array($label, NodeStack::RESERVED_LABELS, true); $suffix++) {
            $label = $base.'-'.$suffix;
        }

        return $label;
    }
}
