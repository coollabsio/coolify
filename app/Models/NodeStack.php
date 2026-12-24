<?php

namespace App\Models;

use App\Enums\NodeOperationStatus;
use App\Services\NodeStack\NodeStackComposeMapper;
use App\Services\NodeStack\NodeStackGitSource;
use App\Traits\ClearsGlobalSearchCache;
use App\Traits\ScopedByAccessGrants;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Database\Eloquent\Relations\HasMany;
use Illuminate\Database\Eloquent\Relations\MorphToMany;
use RuntimeException;

/**
 * A Docker Compose file on a cluster (decision 0023): one workload for each Compose service. Its
 * services reach each other by their bare names in the namespace `dns_label`, and the cluster
 * firewall allows all traffic between them.
 */
class NodeStack extends BaseModel
{
    use ClearsGlobalSearchCache, HasFactory, ScopedByAccessGrants;

    /** Namespaces that Sentinel and Coolify use for other names. */
    public const RESERVED_LABELS = ['default', 'nodes', 'cluster'];

    protected $guarded = [];

    protected $hidden = ['variables'];

    /** The v4 Git options of a Git stack (decision 0033). Its services build with them. */
    protected $attributes = [
        'is_git_submodules_enabled' => true,
        'is_git_lfs_enabled' => true,
        'is_git_shallow_clone_enabled' => true,
        'is_failover_enabled' => true,
    ];

    protected function casts(): array
    {
        return [
            'is_git_submodules_enabled' => 'boolean',
            'is_git_lfs_enabled' => 'boolean',
            'is_git_shallow_clone_enabled' => 'boolean',
            'is_failover_enabled' => 'boolean',
            'compose_parsed' => 'array',
            // The summary of the last change of the Compose file from Git; see SyncNodeStackCompose.
            'compose_changes' => 'array',
            // The generated SERVICE_* values, created once for the stack (passwords, users, URLs).
            'variables' => 'encrypted:array',
        ];
    }

    /** Whether the Compose file comes from a Git repository (step 2 of decision 0023), not from a template. */
    public function hasGitSource(): bool
    {
        return filled($this->git_repository);
    }

    /**
     * The directory of the Compose file in the repository, without leading or trailing `/`. A
     * build context is relative to it.
     */
    public function composeDirectory(): string
    {
        return NodeStackGitSource::composeDirectoryOf($this->base_directory, $this->compose_location);
    }

    /**
     * The configuration of the first revision of a service that builds its image: its command,
     * restart policy, and files, as CreateClusterStack stores them for an image service.
     *
     * @return array<string, mixed>
     */
    public function serviceConfiguration(string $service): array
    {
        $services = NodeStackComposeMapper::services($this->compose_parsed, $this->variables ?? [], $this->hasGitSource() ? $this->composeDirectory() : null);
        foreach ($services as $mapped) {
            if ($mapped['service'] === $service) {
                return NodeStackComposeMapper::revisionConfiguration($mapped);
            }
        }

        return ['restart_policy' => 'unless-stopped'];
    }

    /** `<label>.coolify.internal`, the DNS search domain of every service of the stack. */
    public function searchDomain(): string
    {
        return $this->dns_label.'.coolify.internal';
    }

    /**
     * The `depends_on` of each service: service => [dependency => condition]. A dependency on a
     * service that the stack does not run (a Compose profile) is left out.
     *
     * @return array<string, array<string, string>>
     */
    public function dependencies(): array
    {
        $services = $this->compose_parsed['services'] ?? [];
        $dependencies = [];
        foreach ($services as $name => $service) {
            if (filled($service['profiles'] ?? null)) {
                continue;
            }
            $dependencies[(string) $name] = array_filter(
                NodeStackComposeMapper::dependencies($service['depends_on'] ?? []),
                fn (string $condition, string $dependency): bool => isset($services[$dependency]) && blank($services[$dependency]['profiles'] ?? null),
                ARRAY_FILTER_USE_BOTH,
            );
        }

        return $dependencies;
    }

    /**
     * The services in `depends_on` order: every service after the services it depends on.
     *
     * @param  array<string, array<string, string>>|null  $dependencies  See dependencies().
     * @return list<string>
     *
     * @throws RuntimeException When services depend on each other.
     */
    public function deployOrder(?array $dependencies = null): array
    {
        $dependencies ??= $this->dependencies();
        $order = [];
        $state = [];
        $visit = function (string $service, array $path) use (&$visit, &$order, &$state, $dependencies): void {
            if (($state[$service] ?? null) === 'done') {
                return;
            }
            if (($state[$service] ?? null) === 'visiting') {
                $cycle = [...array_slice($path, (int) array_search($service, $path, true)), $service];
                throw new RuntimeException('The services '.implode(' -> ', $cycle).' depend on each other in a cycle.');
            }
            $state[$service] = 'visiting';
            foreach (array_keys($dependencies[$service] ?? []) as $dependency) {
                $visit((string) $dependency, [...$path, $service]);
            }
            $state[$service] = 'done';
            $order[] = $service;
        };
        foreach (array_keys($dependencies) as $service) {
            $visit((string) $service, []);
        }

        return $order;
    }

    protected static function booted(): void
    {
        static::deleted(fn (NodeStack $stack) => $stack->tags()->detach());
    }

    public function team(): BelongsTo
    {
        return $this->belongsTo(Team::class);
    }

    public function tags(): MorphToMany
    {
        return $this->morphToMany(Tag::class, 'taggable');
    }

    public function project(): BelongsTo
    {
        return $this->belongsTo(Project::class);
    }

    public function environment(): BelongsTo
    {
        return $this->belongsTo(Environment::class);
    }

    public function cluster(): BelongsTo
    {
        return $this->belongsTo(NodeCluster::class, 'node_cluster_id');
    }

    public function githubApp(): BelongsTo
    {
        return $this->belongsTo(GithubApp::class);
    }

    public function gitlabApp(): BelongsTo
    {
        return $this->belongsTo(GitlabApp::class);
    }

    public function giteaApp(): BelongsTo
    {
        return $this->belongsTo(GiteaApp::class);
    }

    public function privateKey(): BelongsTo
    {
        return $this->belongsTo(PrivateKey::class);
    }

    public function workloads(): HasMany
    {
        return $this->hasMany(NodeWorkload::class)->orderBy('id');
    }

    /**
     * The status of the stack in the v4 service format, for `x-status-summary`: `running:<health>`
     * when every service runs (a one-time service that exited with 0 counts as done while the stack
     * should run, not after a stop), `degraded:unhealthy`
     * when only some do, `exited` when none does, and `not deployed` until a first deployment
     * succeeds or leaves a container.
     */
    public function statusSummary(): string
    {
        $workloads = $this->workloads()->get(['id', 'desired_state']);
        if ($workloads->isEmpty()) {
            return 'not deployed';
        }
        $containers = NodeContainer::query()
            ->whereIn('node_workload_id', $workloads->pluck('id'))
            ->where('is_managed', true)
            ->get(['node_workload_id', 'state', 'health_status', 'exit_code', 'restart_count', 'runtime_started_at'])
            ->groupBy('node_workload_id');
        $running = 0;
        $restarting = false;
        $health = collect();
        foreach ($workloads as $workload) {
            $serviceContainers = $containers->get($workload->id, collect());
            $restarting = $restarting || $workload->isRunning() && $serviceContainers->contains(fn (NodeContainer $container): bool => $container->isRestarting());
            $runningContainer = $serviceContainers->firstWhere('state', 'running');
            if ($runningContainer !== null) {
                $running++;
                $health->push($runningContainer->health_status);
            } elseif ($workload->isRunning() && $serviceContainers->contains(fn (NodeContainer $container): bool => $container->exit_code === 0)) {
                $running++;
            }
        }
        if ($running === 0) {
            $deployed = $containers->isNotEmpty() || NodeOperation::query()
                ->whereIn('node_workload_id', $workloads->pluck('id'))
                ->where('command_type', 'workload.deploy.v1')
                ->where('status', NodeOperationStatus::SUCCEEDED)
                ->exists();

            return $deployed ? 'exited' : 'not deployed';
        }
        if ($restarting) {
            return 'degraded:restarting';
        }
        if ($running < $workloads->count() || $health->contains('unhealthy')) {
            return 'degraded:unhealthy';
        }

        return 'running:'.($health->contains('starting') ? 'starting' : ($health->contains('healthy') ? 'healthy' : 'unknown'));
    }

    /** The deploys and rollbacks of the stack, the newest first. */
    public function deployments(): HasMany
    {
        return $this->hasMany(NodeStackDeployment::class)->latest('id');
    }

    /** The volumes that services of the stack share (decision 0024). */
    public function volumes(): HasMany
    {
        return $this->hasMany(NodeVolume::class)->orderBy('id');
    }

    public function link(): ?string
    {
        $project = $this->project()->value('uuid');
        $environment = $this->environment()->value('uuid');
        if ($project === null || $environment === null) {
            return null;
        }

        return route('project.cluster-stack.show', ['project_uuid' => $project, 'environment_uuid' => $environment, 'stack_uuid' => $this->uuid]);
    }
}
