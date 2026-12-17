<?php

namespace App\Services\ClusterMove;

use App\Actions\Node\Build\CreateClusterGitWorkload;
use App\Actions\Node\Build\IssueNodeGitCredential;
use App\Actions\Node\Build\ReadGitComposeFile;
use App\Actions\Node\CreateClusterDockerImageWorkload;
use App\Actions\Node\CreateClusterStack;
use App\Actions\Node\CreateNodeVolume;
use App\Models\Application;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeStack;
use App\Models\NodeVolume;
use App\Models\NodeVolumeMount;
use App\Models\NodeWorkload;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledTask;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\User;
use App\Services\NodeStack\NodeStackCompose;
use App\Services\NodeStack\NodeStackComposeMapper;
use App\Services\NodeStack\NodeStackGitSource;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use RuntimeException;
use Throwable;

/**
 * Maps a v4 Docker Compose application or a v4 service to a cluster stack (decision 0041, with
 * the stacks of decisions 0023, 0024, and 0036). Every service of the stack runs on one Node, as
 * on the v4 server, so services that share a volume stay together.
 *
 * The stack keeps the values of the v4 variables, so the passwords that the v4 data was created
 * with and the custom domains stay. A generated sslip.io domain of the v4 server is left out; the
 * cluster generates its own. The stack is created without domains: they move when it is healthy.
 *
 * Each volume of the stack is found again in the v4 data by its Compose key: a named volume is the
 * Docker volume `<uuid>_<name>`, a relative bind mount is the directory under
 * `/data/coolify/{services|applications}/<uuid>`, and a host path is the same path.
 */
final class ClusterMoveStackMapper
{
    public static function supports(Model $resource): bool
    {
        return $resource instanceof Service || ($resource instanceof Application && $resource->build_pack === 'dockercompose');
    }

    /**
     * The reasons why the resource cannot move, empty when it can. Writes nothing. Each Compose key
     * that Nodes cannot run (decision 0036) is a reason here, before the v4 resource stops.
     *
     * @return list<string>
     */
    public static function check(Model $resource, NodeCluster $cluster, ?Node $targetNode, User $user): array
    {
        try {
            ['compose' => $compose, 'git' => $git] = self::source($resource);
            $yaml = NodeStackCompose::parse($compose);
        } catch (Throwable $exception) {
            return [$exception->getMessage()];
        }
        $teamId = (int) $resource->team()?->id;
        $reason = NodeStackCompose::unavailableReason($yaml, $cluster->supportsUnderscoreNames(), $git?->composeDirectory(), $cluster->supportsPublishedPorts(), $cluster->supportsContainerSocket(), $cluster->supportsWorkloadUser(), $cluster->supportsRuntimeOptions(), $cluster->supportsIsolationOptions());
        if ($reason !== null) {
            return ["This resource cannot run on Nodes. {$reason}"];
        }
        try {
            if (NodeStackCompose::mountsContainerSocket($yaml)) {
                NodeStackCompose::ensureMayMountContainerSocket($user, $teamId, 'This resource');
            }
            NodeStackCompose::ensureMayUseAdminIsolation($user, $teamId, $yaml, 'This resource');
        } catch (Throwable $exception) {
            return [$exception->getMessage()];
        }

        $reasons = [];
        $variables = self::variables($resource);
        $base = $cluster->generatedDomainBase();
        if ($base === null && Str::contains($compose, ['SERVICE_URL_', 'SERVICE_FQDN_'])) {
            $reasons[] = 'Turn on ingress for a server of the cluster to generate the domains of this resource.';
        }
        try {
            $services = NodeStackComposeMapper::services($yaml, NodeStackComposeMapper::variables($yaml, $variables, 'check', (string) ($base ?? 'example.invalid'), $cluster->generatedDomainScheme()), $git?->composeDirectory());
            $conflict = CreateClusterStack::portConflict($cluster, array_column($services, 'published_ports', 'service'));
            if ($conflict !== null) {
                $reasons[] = $conflict;
            }
        } catch (Throwable $exception) {
            $reasons[] = $exception->getMessage();
        }
        if ($reasons !== []) {
            return $reasons;
        }

        try {
            $node = CreateClusterDockerImageWorkload::placementNode($cluster, $targetNode, CreateClusterStack::architectures($cluster, $yaml), $user);
        } catch (Throwable $exception) {
            return [$exception->getMessage()];
        }
        if (self::hasData($resource) && $node->supportsCapability(ClusterMoveMapper::VOLUME_IMPORT) !== true) {
            $reasons[] = "The server {$node->name} cannot receive the data of the volumes. Upgrade Sentinel on the server to a version with ".ClusterMoveMapper::VOLUME_IMPORT.'.';
        }

        return $reasons;
    }

    /**
     * Creates the stopped stack on one Node, with the v4 variables, tags, grants, and scheduled
     * tasks. Its volumes belong to that Node, so the first deploy uses the copied data.
     */
    public static function create(Model $resource, Environment $environment, NodeCluster $cluster, ?Node $targetNode, User $user): NodeStack
    {
        ['compose' => $compose, 'git' => $git] = self::source($resource);
        $yaml = NodeStackCompose::parse($compose);
        $node = CreateClusterDockerImageWorkload::placementNode($cluster, $targetNode, CreateClusterStack::architectures($cluster, $yaml), $user);

        return DB::transaction(function () use ($resource, $environment, $cluster, $user, $compose, $git, $node): NodeStack {
            $stack = CreateClusterStack::run(
                $environment->project,
                $environment,
                $cluster,
                $compose,
                $user,
                $node,
                (string) $resource->name,
                template: $resource instanceof Service ? $resource->service_type : null,
                git: $git,
                variables: self::variables($resource),
                withRoutes: false,
            );
            $workloads = $stack->workloads()->get();
            NodeVolume::query()
                ->where(fn ($query) => $query->where('node_stack_id', $stack->id)->orWhereIn('node_workload_id', $workloads->pluck('id')))
                ->update(['node_id' => $node->id]);
            $stack->tags()->sync($resource->tags()->pluck('tags.id')->all());
            ClusterMoveMapper::copyResourceGrants((string) $resource->uuid, (string) $stack->uuid, (int) $stack->team_id);
            self::copyScheduledTasks($resource, $workloads->keyBy('stack_service'));

            return $stack->refresh();
        });
    }

    /**
     * The Compose file and, for an application, its Git source. A Compose application reads its
     * file from Git again, as each deploy of the stack does.
     *
     * @return array{compose: string, git: ?NodeStackGitSource}
     */
    private static function source(Model $resource): array
    {
        if ($resource instanceof Service) {
            if (blank($resource->docker_compose_raw)) {
                throw new RuntimeException('The service has no Compose file.');
            }

            return ['compose' => (string) $resource->docker_compose_raw, 'git' => null];
        }
        [$repository, $credential] = ClusterMoveMapper::gitSource($resource);
        CreateClusterGitWorkload::ensureSource($resource->environment->project, $repository, $credential);
        $location = filled($resource->docker_compose_location) ? (string) $resource->docker_compose_location : NodeStackGitSource::DEFAULT_COMPOSE_LOCATION;
        $branch = (string) $resource->git_branch;
        $file = ReadGitComposeFile::run($repository, $branch, IssueNodeGitCredential::forSource((int) $resource->team()->id, $credential), $resource->base_directory, $location);

        return ['compose' => $file['content'], 'git' => new NodeStackGitSource($repository, $branch, (string) $resource->base_directory, $location, $file['commit_sha'], $credential)];
    }

    /**
     * The v4 variables by key, without the generated domains of the v4 server.
     *
     * @return array<string, string>
     */
    private static function variables(Model $resource): array
    {
        $server = $resource->destination?->server;

        return $resource->environment_variables()
            ->where('is_preview', false)
            ->get()
            ->reject(fn (EnvironmentVariable $variable): bool => preg_match('/\ASERVICE_(FQDN|URL)_/', (string) $variable->key) === 1
                && ClusterMoveMapper::isGeneratedDomain($server, self::url((string) $variable->real_value)))
            ->mapWithKeys(fn (EnvironmentVariable $variable): array => [(string) $variable->key => (string) $variable->real_value])
            ->all();
    }

    private static function url(string $value): string
    {
        return str_contains($value, '://') ? $value : 'http://'.$value;
    }

    /** Whether the v4 resource has a volume or a directory mount that the move copies. */
    private static function hasData(Model $resource): bool
    {
        return self::records($resource)['volumes']->isNotEmpty() || self::records($resource)['directories']->isNotEmpty();
    }

    /**
     * The v4 volumes and directory mounts of the resource and, for a service, of its parts.
     *
     * @return array{volumes: Collection<int, LocalPersistentVolume>, directories: Collection<int, LocalFileVolume>}
     */
    private static function records(Model $resource): array
    {
        $owners = $resource instanceof Service
            ? $resource->applications()->get()->concat($resource->databases()->get())
            : collect([$resource]);

        return [
            'volumes' => $owners->flatMap(fn (Model $owner) => $owner->persistentStorages()->get())->values(),
            'directories' => $owners->flatMap(fn (Model $owner) => $owner->fileStorages()->where('is_directory', true)->get())->values(),
        ];
    }

    /**
     * The v4 data of a stack volume, by its Compose key (NodeStackComposeMapper), or null when the
     * v4 resource has none: an anonymous volume, or a volume that the v4 resource never created.
     *
     * @param  array{volumes: Collection<int, LocalPersistentVolume>, directories: Collection<int, LocalFileVolume>}  $records
     * @return array{name: string, source: string, host_path: bool, mount_path: string}|null
     */
    private static function v4Source(Model $resource, array $records, string $key, string $mountPath): ?array
    {
        [$kind, $value] = array_pad(explode(':', $key, 2), 2, '');
        $uuid = (string) $resource->uuid;
        $path = match ($kind) {
            'relative' => ($resource instanceof Service ? '/data/coolify/services/' : '/data/coolify/applications/').$uuid.'/'.$value,
            'host' => $value,
            default => null,
        };
        if ($kind === 'named') {
            $volume = $records['volumes']->first(fn (LocalPersistentVolume $volume): bool => blank($volume->host_path) && in_array($volume->name, ["{$uuid}_{$value}", $value], true));

            return $volume === null ? null : ['name' => (string) $volume->name, 'source' => (string) $volume->name, 'host_path' => false, 'mount_path' => $mountPath];
        }
        if ($path === null) {
            return null;
        }
        $known = $records['volumes']->contains(fn (LocalPersistentVolume $volume): bool => rtrim((string) $volume->host_path, '/') === $path)
            || $records['directories']->contains(fn (LocalFileVolume $directory): bool => rtrim((string) $directory->fs_path, '/') === $path);

        return $known ? ['name' => $path, 'source' => $path, 'host_path' => true, 'mount_path' => $mountPath] : null;
    }

    /**
     * Each volume of the stack with its v4 data. A volume that services share is copied once.
     *
     * @return list<array{source: array{name: string, source: string, host_path: bool, mount_path: string}, volume: NodeVolume}>
     */
    public static function dataPairs(Model $resource, NodeStack $stack): array
    {
        $records = self::records($resource);
        $workloads = $stack->workloads()->get()->keyBy('stack_service');
        $pairs = [];
        foreach (self::mappedServices($stack) as $service) {
            $workload = $workloads->get($service['service']);
            if (! $workload instanceof NodeWorkload) {
                continue;
            }
            $mounts = [
                ...array_map(fn (array $volume): array => [...$volume, 'shared' => false], $service['volumes']),
                ...array_map(fn (array $volume): array => [...$volume, 'shared' => true], $service['stack_volumes']),
            ];
            foreach ($mounts as $mount) {
                $path = (string) CreateNodeVolume::normalizeMountPath($mount['path']);
                $volume = $mount['shared']
                    ? NodeVolumeMount::query()->where('node_workload_id', $workload->id)->where('mount_path', $path)->first()?->volume
                    : $workload->volumes()->whereNull('detached_at')->where('mount_path', $path)->first();
                if (! $volume instanceof NodeVolume || isset($pairs[$volume->id])) {
                    continue;
                }
                $source = self::v4Source($resource, $records, (string) $mount['key'], $path);
                if ($source !== null) {
                    $pairs[$volume->id] = ['source' => $source, 'volume' => $volume->load('node')];
                }
            }
        }

        return array_values($pairs);
    }

    /**
     * The domains of each stack service: the v4 domains of the service, and for a generated v4
     * domain the generated domain of the cluster.
     *
     * @return array<string, list<array{scheme: string, host: string, port: int, path: string, noindex: bool}>>
     */
    public static function routesByService(Model $resource, NodeStack $stack): array
    {
        $server = $resource->destination?->server;
        $generatedBase = $stack->cluster?->generatedDomainBase();
        $domains = self::v4Domains($resource);
        $routes = [];
        foreach (self::mappedServices($stack) as $service) {
            $name = $service['service'];
            $entry = $domains[$name] ?? null;
            if ($entry === null || blank($entry['urls'])) {
                continue;
            }
            $defaultPort = (int) ($entry['port'] ?? $service['routes'][0]['port'] ?? 80);
            $serviceRoutes = ClusterMoveMapper::urlRoutes($entry['urls'], $server, $defaultPort, $entry['overrides'], $entry['noindex']);
            $hadGenerated = collect(explode(',', $entry['urls']))->contains(fn (string $url): bool => ClusterMoveMapper::isGeneratedDomain($server, trim($url)));
            if ($hadGenerated && $generatedBase !== null) {
                foreach ($service['routes'] as $route) {
                    if (str_ends_with($route['host'], '.'.$generatedBase)) {
                        $serviceRoutes[] = $entry['port'] === null ? $route : [...$route, 'port' => $entry['port']];
                    }
                }
            }
            $routes[$name] = collect($serviceRoutes)->unique(fn (array $route): string => $route['host'].$route['path'])->values()->all();
        }

        return array_filter($routes);
    }

    /**
     * The v4 domains of each Compose service, with the container port that v4 routes a domain
     * without a port to: the `# port:` of the template, or the first port of the Compose service.
     *
     * @return array<string, array{urls: string, port: ?int, overrides: array<string, int|string>, noindex: list<string>}>
     */
    private static function v4Domains(Model $resource): array
    {
        if ($resource instanceof Service) {
            return $resource->applications()->get()
                ->mapWithKeys(fn (ServiceApplication $application): array => [(string) $application->name => [
                    'urls' => (string) $application->fqdn,
                    'port' => $application->getRequiredPort(),
                    'overrides' => (array) ($application->domain_port_overrides ?? []),
                    'noindex' => (array) ($application->noindex_domains ?? []),
                ]])
                ->all();
        }
        $domains = json_decode((string) $resource->docker_compose_domains, true);
        $services = $resource->composeServicesWithoutParse();

        return collect(is_array($domains) ? $domains : [])
            ->mapWithKeys(fn ($domain, $service): array => [(string) $service => [
                'urls' => (string) data_get($domain, 'domain', ''),
                'port' => is_array($services[$service] ?? null) ? firstDockerComposeServicePort($services[$service]) : null,
                'overrides' => (array) ($resource->domain_port_overrides ?? []),
                'noindex' => (array) ($resource->noindex_domains ?? []),
            ]])
            ->all();
    }

    /**
     * Saves the v4 domains for Move back and removes them from the v4 resource.
     *
     * @return array<string, mixed> The saved domains.
     */
    public static function takeV4Domains(Model $resource): array
    {
        if ($resource instanceof Service) {
            $saved = $resource->applications()->whereNotNull('fqdn')->pluck('fqdn', 'id')->map(fn ($fqdn): string => (string) $fqdn)->all();
            ServiceApplication::query()->whereKey(array_keys($saved))->update(['fqdn' => null]);

            return ['service_applications' => $saved];
        }
        $saved = ['docker_compose_domains' => $resource->docker_compose_domains];
        $resource->update(['docker_compose_domains' => null]);

        return $saved;
    }

    /** @param  array<string, mixed>  $saved  See takeV4Domains(). */
    public static function restoreV4Domains(Model $resource, array $saved): void
    {
        if ($resource instanceof Service) {
            foreach ((array) ($saved['service_applications'] ?? []) as $id => $fqdn) {
                ServiceApplication::query()->where('service_id', $resource->id)->whereKey($id)->update(['fqdn' => $fqdn]);
            }

            return;
        }
        if (array_key_exists('docker_compose_domains', $saved)) {
            $resource->update(['docker_compose_domains' => $saved['docker_compose_domains']]);
        }
    }

    /**
     * The settings that the stack does not have and that have a value.
     *
     * @return list<string>
     */
    public static function lostSettings(Model $resource): array
    {
        $server = $resource->destination?->server;
        $lost = ClusterMoveCoverage::lostSettings($resource->getTable(), $resource->getAttributes());
        if ($resource instanceof Service) {
            foreach ($resource->applications()->get() as $application) {
                foreach (ClusterMoveCoverage::lostSettings('service_applications', $application->getAttributes()) as $label) {
                    $lost[] = "{$application->name}: {$label}";
                }
            }
            $databases = $resource->databases()->get();
            foreach ($databases as $database) {
                foreach (ClusterMoveCoverage::lostSettings('service_databases', $database->getAttributes()) as $label) {
                    $lost[] = "{$database->name}: {$label}";
                }
            }
            if (ScheduledDatabaseBackup::query()->where('database_type', (new ServiceDatabase)->getMorphClass())->whereIn('database_id', $databases->pluck('id'))->exists()) {
                $lost[] = 'Database backups of the service (set them up again on the cluster)';
            }
        } else {
            $lost = [...$lost, ...ClusterMoveCoverage::lostSettings('application_settings', $resource->settings?->getAttributes() ?? [])];
            if ($resource->activeComposeImageOverrides() !== []) {
                $lost[] = 'Image overrides of security updates (change the images in the Compose file)';
            }
        }
        $hasGenerated = collect(self::v4Domains($resource))
            ->contains(fn (array $entry): bool => collect(explode(',', $entry['urls']))->contains(fn (string $url): bool => ClusterMoveMapper::isGeneratedDomain($server, trim($url))));
        if ($hasGenerated) {
            $lost[] = 'Generated sslip.io domains of the v4 server (the cluster generates new ones)';
        }

        return array_values(array_unique($lost));
    }

    /**
     * The services of the stack as NodeStackComposeMapper maps them.
     *
     * @return list<array<string, mixed>>
     */
    private static function mappedServices(NodeStack $stack): array
    {
        return NodeStackComposeMapper::services($stack->compose_parsed ?? [], $stack->variables ?? [], $stack->hasGitSource() ? $stack->composeDirectory() : null);
    }

    /**
     * Copies each scheduled task to the stack service of its container. A task without a container
     * runs in the first service.
     *
     * @param  Collection<string, NodeWorkload>  $workloads  By service.
     */
    private static function copyScheduledTasks(Model $resource, Collection $workloads): void
    {
        $resource->scheduled_tasks()->get()->each(function (ScheduledTask $task) use ($workloads): void {
            $workload = $workloads->get((string) $task->container) ?? $workloads->first();
            if ($workload === null) {
                return;
            }
            ScheduledTask::query()->create([
                'name' => $task->name,
                'command' => $task->command,
                'frequency' => $task->frequency,
                'timeout' => $task->timeout,
                'enabled' => $task->enabled,
                'use_shell' => $task->use_shell,
                'node_workload_id' => $workload->id,
                'team_id' => $workload->team_id,
            ]);
        });
    }
}
