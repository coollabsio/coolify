<?php

namespace App\Actions\Search;

use App\Actions\Project\NewResource\CreatePendingResource;
use App\Models\Environment;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Models\User;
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

    private function placeableServer(int $serverId): ?Server
    {
        $server = Server::ownedByCurrentTeam()->find($serverId);

        return $server && Gate::allows('placeResource', $server) ? $server : null;
    }
}
