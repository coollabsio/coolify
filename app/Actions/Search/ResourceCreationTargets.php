<?php

namespace App\Actions\Search;

use App\Actions\Project\NewResource\CreatePendingResource;
use App\Models\Environment;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Models\User;
use App\Support\ClusterTargets;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The steps of "new resource" in the global search: pick a server, a destination on it, a project, and an
 * environment, then open the resource creation page. The Livewire palette (Livewire\GlobalSearch) and its
 * Svelte version (Web\SearchController) use this action. Every list is limited to the session team; servers
 * also to the ones the user may place resources on.
 *
 * Each step returns ['items' => [...]] or ['error' => message] (the message of the Livewire error toast).
 */
class ResourceCreationTargets
{
    use AsAction;

    /** The error toast when a cluster or cluster server cannot be chosen. */
    public const TARGET_NOT_AVAILABLE_MESSAGE = 'This target is not available.';

    /** The error toast when choose() refuses the choice. */
    public const CHOICE_NOT_FOUND_MESSAGE = 'Server, destination, project, or environment not found.';

    /**
     * @return array{items: list<array{id: int, name: string, description: string|null}>}
     */
    public function servers(): array
    {
        $servers = Server::isUsable()->get()
            ->filter(fn (Server $server) => Gate::allows('placeResource', $server))
            ->sortBy('name');

        return ['items' => $servers->map(fn (Server $server) => [
            'id' => $server->id,
            'name' => $server->name,
            'description' => $server->description,
        ])->values()->all()];
    }

    /**
     * @return array{items: list<array{uuid: string, name: string, network: string}>}|array{error: string}
     */
    public function destinations(int $serverId): array
    {
        $server = $this->placeableServer($serverId);

        if (! $server) {
            return ['error' => 'Server not found'];
        }

        $destinations = $server->destinations();

        if ($destinations->isEmpty()) {
            return ['error' => 'No destinations found on this server'];
        }

        return ['items' => $destinations->map(fn ($destination) => [
            'uuid' => $destination->uuid,
            'name' => $destination->name,
            'network' => $destination->network ?? 'default',
        ])->values()->all()];
    }

    /**
     * @return array{items: list<array{uuid: string, name: string, description: string|null}>}|array{error: string}
     */
    public function projects(): array
    {
        $projects = Project::where('team_id', currentTeam()->id)->get();

        if ($projects->isEmpty()) {
            return ['error' => 'Please create a project first'];
        }

        return ['items' => $projects->map(fn (Project $project) => [
            'uuid' => $project->uuid,
            'name' => $project->name,
            'description' => $project->description,
        ])->values()->all()];
    }

    /**
     * @return array{items: list<array{uuid: string, name: string, description: string|null}>}|array{error: string}|null
     */
    public function environments(string $projectUuid): ?array
    {
        $project = Project::ownedByCurrentTeam()->where('uuid', $projectUuid)->first();

        if (! $project) {
            return null;
        }

        $environments = $project->environments;

        if ($environments->isEmpty()) {
            return ['error' => 'No environments found in project'];
        }

        return ['items' => $environments->map(fn ($environment) => [
            'uuid' => $environment->uuid,
            'name' => $environment->name,
            'description' => $environment->description,
        ])->values()->all()];
    }

    /**
     * Remembers the choice for the creation page and returns its route parameters, or null when a choice
     * is not one the user can make (an unknown type, or a server, destination, project, or environment
     * outside the session team or the access of the user).
     *
     * @return array<string, int|string>|null
     */
    public function choose(User $user, string $type, int $serverId, string $destinationUuid, string $projectUuid, string $environmentUuid): ?array
    {
        if (! $this->resolve($user, $type, $serverId, $destinationUuid, $projectUuid, $environmentUuid)) {
            return null;
        }

        $parameters = [
            'project_uuid' => $projectUuid,
            'environment_uuid' => $environmentUuid,
            'type' => $type,
            'destination' => $destinationUuid,
            'server_id' => $serverId,
        ];
        CreatePendingResource::rememberChosenCreation($parameters);

        return $parameters;
    }

    /** @return array{Project, Environment, StandaloneDocker|SwarmDocker}|null */
    public function resolve(User $user, string $type, int $serverId, string $destinationUuid, string $projectUuid, string $environmentUuid): ?array
    {
        $item = collect(BuildCreatableItems::run($user))->firstWhere('type', $type);
        if (! isset($item['resourceType'])) {
            return null;
        }

        $destination = $this->placeableServer($serverId)?->destinations()->firstWhere('uuid', $destinationUuid);
        $project = Project::ownedByCurrentTeam()->where('uuid', $projectUuid)->first();
        $environment = $project?->environments()->where('uuid', $environmentUuid)->first();

        return $destination && $environment ? [$project, $environment, $destination] : null;
    }

    /**
     * The clusters and their servers for a type, listed with the Docker servers like the target step of the New
     * Resource page: only types that run on clusters, servers where the user may place resources, on a ready network.
     *
     * @return list<array{kind: string, uuid: string, name: string, description: string}>
     */
    public function clusterTargets(string $type): array
    {
        if (! nodesEnabled() || ! ClusterTargets::runsOnClusters($type)) {
            return [];
        }
        $targets = [];
        $clusters = NodeCluster::query()->where('team_id', currentTeam()->id)->orderBy('name')
            ->with(['nodes' => fn ($query) => $query->where('is_usable', true)->whereIn('role', ['worker', 'controller-worker'])->onDeployableClusterNetwork()->orderBy('name')])
            ->get();
        foreach ($clusters as $cluster) {
            $nodes = $cluster->nodes->filter(fn (Node $node): bool => Gate::allows('placeResource', $node));
            if ($nodes->isEmpty()) {
                continue;
            }
            $targets[] = ['kind' => 'cluster', 'uuid' => $cluster->uuid, 'name' => $cluster->name, 'description' => 'Cluster · Coolify picks the server'];
            foreach ($nodes as $node) {
                $targets[] = ['kind' => 'server', 'uuid' => $node->uuid, 'name' => $node->name, 'description' => 'Server of cluster '.$cluster->name];
            }
        }

        return $targets;
    }

    public function hasClusterTarget(string $type, string $kind, string $uuid): bool
    {
        return collect($this->clusterTargets($type))->contains(fn (array $target): bool => $target['kind'] === $kind && $target['uuid'] === $uuid);
    }

    /**
     * choose() for a cluster (`cluster`) or a cluster server (`server`) instead of a Docker server.
     *
     * @return array<string, string>|null
     */
    public function chooseClusterTarget(string $type, string $kind, string $uuid, string $projectUuid, string $environmentUuid): ?array
    {
        $project = Project::ownedByCurrentTeam()->where('uuid', $projectUuid)->first();
        if (! $project?->environments()->where('uuid', $environmentUuid)->exists() || ! $this->hasClusterTarget($type, $kind, $uuid)) {
            return null;
        }
        $parameters = ['project_uuid' => $projectUuid, 'environment_uuid' => $environmentUuid, 'type' => $type, $kind => $uuid];
        CreatePendingResource::rememberChosenCreation($parameters);

        return $parameters;
    }

    private function placeableServer(int $serverId): ?Server
    {
        $server = Server::ownedByCurrentTeam()->find($serverId);

        return $server && Gate::allows('placeResource', $server) ? $server : null;
    }
}
