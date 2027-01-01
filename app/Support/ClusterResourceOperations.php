<?php

namespace App\Support;

use App\Actions\Node\CloneClusterStack;
use App\Actions\Node\CloneClusterWorkload;
use App\Actions\Node\MoveClusterResource;
use App\Models\Environment;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Project;
use App\Models\User;
use Illuminate\Database\Eloquent\Collection;
use Illuminate\Support\Facades\Gate;
use RuntimeException;

/**
 * The Resource Operations page of a cluster application, database, or stack, for both UIs: Livewire
 * Project\Shared\ClusterResourceOperations and Sections\ClusterResourceOperationsSection (Svelte). Cloning and moving stay inside
 * the team of the resource; the session team can differ after a team switch.
 */
final class ClusterResourceOperations
{
    /** Clones the resource and returns the page of the clone. */
    public static function clone(NodeWorkload|NodeStack $resource, int|string|null $environmentId, User $user): string
    {
        $environment = self::environment($resource, $environmentId, $user);
        $clone = $resource instanceof NodeStack
            ? CloneClusterStack::run($resource, $environment, $user)
            : CloneClusterWorkload::run($resource, $environment, $user);
        auditLog('ui.resource.cloned', [...self::auditContext($resource, $environment), 'clone_uuid' => $clone->uuid]);

        return $clone->link() ?? route('dashboard');
    }

    /** Moves the resource and returns its page in the new environment. */
    public static function move(NodeWorkload|NodeStack $resource, int|string|null $environmentId, User $user): string
    {
        $environment = self::environment($resource, $environmentId, $user);
        MoveClusterResource::run($resource, $environment);
        auditLog('ui.resource.moved', self::auditContext($resource, $environment));

        return $resource->refresh()->link() ?? route('dashboard');
    }

    /** @return Collection<int, Project> The projects of the team of the resource, with their environments. */
    public static function projects(NodeWorkload|NodeStack $resource): Collection
    {
        return Project::query()->where('team_id', $resource->team_id)->with('environments')->orderByRaw('LOWER(name)')->get();
    }

    /** @return 'stack'|'database'|'application' */
    public static function kind(NodeWorkload|NodeStack $resource): string
    {
        return match (true) {
            $resource instanceof NodeStack => 'stack',
            $resource->isDatabase() => 'database',
            default => 'application',
        };
    }

    /** The target environment in the team of the resource. The user may change the resource and create resources there. */
    private static function environment(NodeWorkload|NodeStack $resource, int|string|null $environmentId, User $user): Environment
    {
        Gate::forUser($user)->authorize('update', $resource);
        $environment = Environment::query()->whereRelation('project', 'team_id', $resource->team_id)->find($environmentId)
            ?? throw new RuntimeException('Environment not found.');
        Gate::forUser($user)->authorize('createAnyResource', [$environment]);

        return $environment;
    }

    /** @return array<string, int|string|null> */
    private static function auditContext(NodeWorkload|NodeStack $resource, Environment $environment): array
    {
        return [
            'team_id' => $resource->team_id,
            'resource_uuid' => $resource->uuid,
            'resource_name' => $resource->name,
            'resource_type' => class_basename($resource),
            'environment_id' => $environment->id,
        ];
    }
}
