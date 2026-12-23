<?php

namespace App\Actions\Shared;

use App\Models\Environment;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Gate;
use RuntimeException;

/**
 * The targets of cloning, moving, and migrating a resource (Livewire Project\Shared\ResourceOperations and
 * Sections\ResourceOperationsSection). Cloning and moving stay inside the team of the resource; the session team can
 * differ after a team switch.
 */
class ResourceOperationTargets
{
    public static function teamId(Model $resource): int
    {
        return $resource->team()?->id ?? throw new RuntimeException('The resource has no team.');
    }

    public static function environment(Model $resource, int|string|null $environmentId): ?Environment
    {
        return Environment::query()
            ->whereRelation('project', 'team_id', self::teamId($resource))
            ->find($environmentId);
    }

    /**
     * A destination of a server in the team of the resource that can host resources. Authorizes `placeResource` on
     * its server.
     */
    public static function destination(Model $resource, ?string $uuid): StandaloneDocker|SwarmDocker|null
    {
        if (blank($uuid)) {
            return null;
        }

        $teamId = self::teamId($resource);
        $destination = StandaloneDocker::query()->whereRelation('server', 'team_id', $teamId)->where('uuid', $uuid)->first()
            ?? SwarmDocker::query()->whereRelation('server', 'team_id', $teamId)->where('uuid', $uuid)->first();
        if (! $destination?->server?->canHostResources()) {
            return null;
        }
        Gate::authorize('placeResource', $destination->server);

        return $destination;
    }

    /**
     * The configuration page of a resource, at its resource operations.
     */
    public static function configurationUrl(Model $resource, string $projectUuid, string $environmentUuid): ?string
    {
        $type = $resource->type();
        $parameters = ['project_uuid' => $projectUuid, 'environment_uuid' => $environmentUuid];

        $url = match (true) {
            $type === 'application' => route('project.application.configuration', [...$parameters, 'application_uuid' => $resource->uuid]),
            str($type)->startsWith('standalone-') => route('project.database.configuration', [...$parameters, 'database_uuid' => $resource->uuid]),
            $type === 'service' => route('project.service.configuration', [...$parameters, 'service_uuid' => $resource->uuid]),
            default => null,
        };

        return $url === null ? null : $url.'#resource-operations';
    }
}
