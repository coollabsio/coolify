<?php

namespace App\Actions\Node;

use App\Enums\NodeWorkloadDesiredState;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\NodeWorkload;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledTask;
use App\Models\User;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;

/**
 * Clones a cluster application or database into an environment of its team, like the v4 Clone
 * resource. The clone runs on the same cluster and starts stopped. It gets the settings, the
 * variables, the scheduled tasks, the backup schedules, and the volume definitions of the source.
 * Its volumes start empty: copying data is a volume transfer (decision 0007). Domains and
 * published ports are not copied, because each one can belong to only one workload.
 */
class CloneClusterWorkload
{
    use AsAction;

    /** Columns of the source that the clone does not take: identity, placement, routing, and runtime state. */
    private const NOT_COPIED = [
        'id', 'uuid', 'created_at', 'updated_at', 'name', 'project_id', 'environment_id', 'internal_dns_name',
        'desired_state', 'domains', 'domain_routes', 'resource_type', 'resource_id', 'preview_of_id', 'pull_request_id',
        'pull_request_ref', 'pull_request_url', 'pull_request_from_fork', 'pull_request_comment_id', 'failover_state',
        'failover_started_at', 'is_failover_paused', 'exit_code', ...NodeWorkload::MANUAL_WEBHOOK_SECRETS,
    ];

    public function handle(NodeWorkload $source, Environment $environment, User $requestedBy): NodeWorkload
    {
        if ($source->isPreview() || $source->node_stack_id !== null) {
            throw new RuntimeException('Clone the application of a preview, or the stack of a service.');
        }
        $project = $environment->project;
        if ($project === null || (int) $project->team_id !== (int) $source->team_id) {
            throw new RuntimeException('The environment does not belong to the team of this resource.');
        }
        CreateClusterDockerImageWorkload::ensureMayCreate($requestedBy, $environment, null);
        $cluster = $source->cluster() ?? throw new RuntimeException('This resource does not run on a cluster.');
        if (! $cluster->acceptsNewResources()) {
            throw new RuntimeException('The cluster network is not ready.');
        }
        // The image runs on the CPU architecture of the current server, so the clone goes to a server of the same one.
        $architecture = $source->nodes()->first()?->cpuArchitecture();
        $architectures = $architecture === null ? null : [$architecture];

        return DB::transaction(function () use ($source, $project, $environment, $cluster, $architectures, $requestedBy): NodeWorkload {
            $node = CreateClusterDockerImageWorkload::placementNode($cluster, null, $architectures, $requestedBy);
            $clone = $source->replicate(self::NOT_COPIED)->fill([
                'project_id' => $project->id,
                'environment_id' => $environment->id,
                'name' => CreateClusterDockerImageWorkload::uniqueName($environment, Str::limit('clone-of-'.$source->name, 200, '')),
                'desired_state' => NodeWorkloadDesiredState::STOPPED,
            ]);
            $clone->save();

            // A Git application without a build has no revision yet: its first build creates one.
            $revision = $source->revisions()->latest('id')->first();
            if ($revision !== null) {
                // The deploy adds the volumes, health check, ports, and file mounts of the clone (PrepareNodeWorkloadRevision).
                $clone->createRevision($revision->image, Arr::except($revision->configuration ?? [], ['volumes', 'health_check', 'ports', 'file_mounts']));
            }
            $clone->nodes()->attach($node);
            foreach ($source->volumes()->whereNull('detached_at')->orderBy('id')->get() as $volume) {
                CreateNodeVolume::run($clone, $volume->name, $volume->mount_path);
            }
            self::copyVariables($source, $clone);
            self::copyScheduledTasks($source, $clone);
            $clone->tags()->attach($source->tags()->pluck('tags.id'));
            foreach (ScheduledDatabaseBackup::query()->where('database_type', $source->getMorphClass())->where('database_id', $source->id)->get() as $backup) {
                $copy = $backup->replicate(['id', 'created_at', 'updated_at'])->fill([
                    'uuid' => new_public_id(),
                    'database_id' => $clone->id,
                    'team_id' => $clone->team_id,
                ]);
                $copy->save();
                $backup->copyS3StoragesTo($copy);
            }
            EnsureNodeWorkloadDnsNames::run($node);

            return $clone->refresh();
        });
    }

    /** Copies the production and preview variables without the created hooks, like v4 clone_application(). */
    public static function copyVariables(NodeWorkload $source, NodeWorkload $clone, bool $onlyMissing = false): void
    {
        $existing = $onlyMissing ? $clone->environment_variables()->pluck('key')->flip() : collect();
        $variables = $source->environment_variables()->get()->concat($source->environment_variables_preview()->get());
        foreach ($variables as $variable) {
            if (! $variable->is_preview && $existing->has($variable->key)) {
                continue;
            }
            EnvironmentVariable::withoutEvents(fn () => $variable->replicate(['id', 'created_at', 'updated_at'])->fill([
                'resourceable_id' => $clone->id,
                'resourceable_type' => $clone->getMorphClass(),
            ])->save());
        }
    }

    public static function copyScheduledTasks(NodeWorkload $source, NodeWorkload $clone): void
    {
        foreach ($source->scheduled_tasks()->get() as $task) {
            /** @var ScheduledTask $task */
            $task->replicate(['id', 'created_at', 'updated_at'])->fill([
                'uuid' => new_public_id(),
                'node_workload_id' => $clone->id,
                'team_id' => $clone->team_id,
            ])->save();
        }
    }
}
