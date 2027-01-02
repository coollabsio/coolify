<?php

namespace App\Actions\Shared;

use App\Actions\Application\StopApplicationOneServer;
use App\Actions\Docker\GetContainersStatus;
use App\Events\ApplicationStatusChanged;
use App\Models\Application;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Services\Access\BuildServerAccess;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;

/**
 * The servers of a resource (Livewire Project\Shared\Destination and its Svelte endpoints in
 * Sections\ServersSection): the networks that can be added, and adding, promoting, removing, stopping, and redeploying
 * an application on one of its servers. The caller authorizes the resource (`update` or `deploy`, like the Livewire
 * method) first. Every server and network is looked up in the team of the resource.
 *
 * A method that cannot run answers a toast [title, description] for the user instead of throwing.
 */
class ResourceServerOperations
{
    private function __construct(private Model $resource) {}

    public static function for(Model $resource): self
    {
        return new self($resource);
    }

    /**
     * The networks of other usable servers that the user may place the resource on (Destination::loadData()).
     *
     * @return Collection<int, StandaloneDocker>
     */
    public function availableNetworks(): Collection
    {
        $attached = collect([$this->resource->destination])->merge($this->resource->additional_networks);

        $networks = $this->usableResourceServers()
            ->get()
            ->filter(fn (Server $server) => $server->canHostResources() && Gate::allows('placeResource', $server))
            ->map(fn (Server $server) => $server->standaloneDockers)
            ->flatten();
        $networks = $networks->reject(fn ($network) => $attached->pluck('id')->contains($network->id));
        $networks = $networks->reject(fn ($network) => $this->resource->destination->server->id == $network->server->id);
        if ($this->resource?->additional_servers?->count() > 0) {
            $networks = $networks->reject(fn ($network) => $this->resource->additional_servers->pluck('id')->contains($network->server->id));
        }

        return $networks->values();
    }

    /**
     * Destination::stop(): stops the application on one of its servers. Aborts 404 for another server.
     */
    public function stop(int $serverId): void
    {
        abort_unless($this->resource instanceof Application, 404);
        $server = $this->resourceServers()->findOrFail($serverId);
        if (! $this->runsOnServer($server)) {
            abort(404);
        }
        StopApplicationOneServer::run($this->resource, $server);
        auditLog('ui.application.destination_stopped', [
            'team_id' => $this->resource->team()?->id,
            'application_uuid' => $this->resource->uuid,
            'application_name' => $this->resource->name,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
        ]);
        $this->refreshServers();
    }

    /**
     * Destination::redeploy(): queues a deployment on one server of the application.
     *
     * @return array{toast?: array{0: 'error'|'success', 1: string, 2: string}, deployment_uuid?: string}
     */
    public function redeploy(int $networkId, int $serverId): array
    {
        abort_unless($this->resource instanceof Application, 404);
        if ($this->resource->additional_servers->count() > 0 && str($this->resource->docker_registry_image_name)->isEmpty()) {
            return ['toast' => ['error', 'Failed to deploy.', 'Before deploying to multiple servers, you must first set a Docker image in the General tab.<br>More information here: <a target="_blank" class="underline" href="https://coolify.io/docs/knowledge-base/server/multiple-servers">documentation</a>']];
        }
        $server = $this->findUsableServer($serverId, 'Failed to deploy.');
        if (is_array($server)) {
            return ['toast' => $server];
        }
        $destination = $server->standaloneDockers->where('id', $networkId)->firstOrFail();
        if (! $this->isAttachedDestination($destination, $server)) {
            abort(404);
        }
        $deploymentUuid = new_public_id();
        $result = queue_application_deployment(
            deployment_uuid: $deploymentUuid,
            application: $this->resource,
            server: $server,
            destination: $destination,
            only_this_server: true,
            no_questions_asked: true,
        );
        if ($result['status'] === 'queue_full') {
            return ['toast' => ['error', 'Deployment queue full', $result['message']]];
        }
        if ($result['status'] === 'skipped') {
            return ['toast' => ['success', 'Deployment skipped', $result['message']]];
        }

        return ['deployment_uuid' => $deploymentUuid];
    }

    /**
     * Destination::promote(): makes an additional network of the resource its primary destination.
     *
     * @return array{0: 'error', 1: string, 2: string}|null
     */
    public function promote(int $networkId, int $serverId): ?array
    {
        $server = $this->findUsableServer($serverId, 'Failed to promote.');
        if (is_array($server)) {
            return $server;
        }
        // The primary destination becomes an additional network, and those are standalone Docker networks only.
        if ($this->resource->destination_type !== StandaloneDocker::class) {
            return ['error', 'Failed to promote.', 'The primary server uses Docker Swarm, so it cannot become an additional server.'];
        }
        $network = StandaloneDocker::query()->where('server_id', $server->id)->findOrFail($networkId);
        if (! $this->resource->additional_networks()->wherePivot('server_id', $server->id)->whereKey($network->id)->exists()) {
            abort(404);
        }
        $this->resource->getConnection()->transaction(function () use ($network, $server) {
            $mainDestination = $this->resource->destination;
            $this->resource->update([
                'destination_id' => $network->id,
                'destination_type' => StandaloneDocker::class,
            ]);
            $this->resource->additional_networks()
                ->wherePivot('server_id', $server->id)
                ->detach($network->id);
            $this->resource->additional_networks()->attach($mainDestination->id, ['server_id' => $mainDestination->server->id]);
        });
        $this->resource->refresh();
        $this->refreshServers();

        return null;
    }

    /**
     * Destination::addServer(): adds a network of another server as an additional destination. Authorizes
     * `placeResource` on the server.
     *
     * @return array{0: 'error', 1: string, 2: string}|null
     */
    public function add(int $networkId, int $serverId): ?array
    {
        $server = $this->findUsableServer($serverId, 'Failed to add server.');
        if (is_array($server)) {
            return $server;
        }
        Gate::authorize('placeResource', $server);
        $network = StandaloneDocker::query()->where('server_id', $server->id)->findOrFail($networkId);
        $reason = $this->resource instanceof Application
            ? $this->resource->additionalServersUnavailableReason($server)
            : 'Only applications can use multiple servers.';
        if ($reason) {
            return ['error', 'Failed to add server.', $reason];
        }

        BuildServerAccess::authorizeAdditionalServer($this->resource, $server);

        $this->resource->additional_networks()->syncWithoutDetaching([
            $network->id => ['server_id' => $server->id],
        ]);

        return null;
    }

    /**
     * Destination::removeServer() after the password check: stops the application on the server and removes the
     * network. The main destination cannot be removed. A server that does not respond cannot stop the containers,
     * and is still removed, with a warning toast.
     *
     * @return array{0: 'error'|'warning', 1: string, 2?: string}|null An error toast when nothing was removed
     *
     * @throws \RuntimeException when the server responds but a container does not stop; nothing is removed
     */
    public function remove(int $networkId, int $serverId): ?array
    {
        if ($this->resource->destination->server->id == $serverId && $this->resource->destination->id == $networkId) {
            return ['error', 'You are trying to remove the main server.'];
        }
        $server = $this->resourceServers()->findOrFail($serverId);
        $responds = $server->isFunctional();
        if ($responds) {
            try {
                StopApplicationOneServer::run($this->resource, $server);
            } catch (\RuntimeException $e) {
                // SSH exits with 255 for its own errors: the server went down after the last connection check.
                if ($e->getCode() !== 255) {
                    throw $e;
                }
                $responds = false;
            }
        }
        $warning = $responds ? null : ['warning', "Server {$server->name} does not respond, so the containers of this application may still run there."];
        $this->resource->additional_networks()
            ->wherePivot('server_id', $serverId)
            ->detach($networkId);
        ApplicationStatusChanged::dispatch(data_get($this->resource, 'environment.project.team.id'));

        return $warning;
    }

    /**
     * Destination::refreshServers() without the Livewire refresh: reads the container status of the primary server.
     */
    public function refreshServers(): void
    {
        GetContainersStatus::run($this->resource->destination->server);
    }

    private function resourceServers(): Builder
    {
        return Server::query()
            ->where('team_id', $this->resource->team()->id)
            ->with('settings', 'standaloneDockers')
            ->orderBy('name');
    }

    private function usableResourceServers(): Builder
    {
        return $this->resourceServers()
            ->whereRelation('settings', 'is_reachable', true)
            ->whereRelation('settings', 'is_usable', true)
            ->whereRelation('settings', 'is_swarm_worker', false)
            ->whereRelation('settings', 'force_disabled', false);
    }

    /**
     * A server of the resource team that can take a deployment, or the error toast when it is not usable right now.
     *
     * @return Server|array{0: 'error', 1: string, 2: string}
     */
    private function findUsableServer(int $serverId, string $title): Server|array
    {
        $server = $this->resourceServers()->findOrFail($serverId);
        $settings = $server->settings;

        if (! $settings->is_reachable || ! $settings->is_usable) {
            return ['error', $title, "The server {$server->name} is not reachable. Check the connection on the server page and try again."];
        }

        if ($settings->force_disabled || $settings->is_swarm_worker || ! $server->canHostResources()) {
            return ['error', $title, "The server {$server->name} cannot host resources."];
        }

        return $server;
    }

    /**
     * Whether the application runs on the server, as its main server or as an additional server.
     */
    private function runsOnServer(Server $server): bool
    {
        return $this->resource->destination->server_id == $server->id
            || $this->resource->additional_networks()->wherePivot('server_id', $server->id)->exists();
    }

    /**
     * Whether the network is the main destination or an additional network of the application on the server.
     */
    private function isAttachedDestination(StandaloneDocker $destination, Server $server): bool
    {
        if ($this->resource->destination_type === StandaloneDocker::class && $this->resource->destination_id == $destination->id) {
            return true;
        }

        return $this->resource->additional_networks()->wherePivot('server_id', $server->id)->whereKey($destination->id)->exists();
    }
}
