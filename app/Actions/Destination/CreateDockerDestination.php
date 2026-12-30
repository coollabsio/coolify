<?php

namespace App\Actions\Destination;

use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Validates and saves a new Docker network destination (a standalone Docker network, or a Swarm network on a
 * Swarm server). The Livewire "New destination" form (Livewire\Destination\New\Docker) and its Svelte version
 * (Web\DestinationController::store()) use this action. The caller authorizes `update` on the server and makes
 * sure that the server is a usable server of the team.
 */
class CreateDockerDestination
{
    use AsAction;

    public const NAME_RULES = ['required', 'string'];

    public const NETWORK_RULES = ['required', 'string', 'max:255', 'regex:/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/'];

    public const RESERVED_NETWORK_NAMES = ['bridge', 'host', 'none'];

    /**
     * @throws ValidationException with the field keys `name` and `network`
     * @throws \Exception when the server has this network already
     */
    public function handle(Server $server, mixed $name, mixed $network): StandaloneDocker|SwarmDocker
    {
        Validator::make(
            ['name' => $name, 'network' => $network],
            ['name' => self::NAME_RULES, 'network' => self::NETWORK_RULES],
        )->validate();

        $isSwarm = $server->isSwarm();
        $problem = self::networkError($server, (string) $network, ! $isSwarm);
        if ($problem !== null) {
            if ($problem['field'] !== null) {
                throw ValidationException::withMessages([$problem['field'] => $problem['message']]);
            }

            throw new \Exception($problem['message']);
        }

        $existing = $isSwarm ? $server->swarmDockers() : $server->standaloneDockers();
        if ($existing->where('network', $network)->exists()) {
            throw new \Exception('Network already added to this server.');
        }

        $attributes = ['name' => $name, 'network' => $network, 'server_id' => $server->id];
        $docker = $isSwarm ? SwarmDocker::create($attributes) : StandaloneDocker::create($attributes);

        auditLog('ui.destination.created', [
            'team_id' => $server->team_id,
            'destination_uuid' => $docker->uuid,
            'destination_name' => $docker->name,
            'destination_type' => $isSwarm ? 'swarm' : 'standalone',
            'server_uuid' => $server->uuid,
        ]);

        return $docker;
    }

    /**
     * Checks that a new destination can use this network: not a Docker built-in, and for a standalone
     * destination not a network that already exists on the server.
     *
     * @return array{status: int, message: string, field: string|null}|null the error, or null when the network can be used
     */
    public static function networkError(Server $server, string $network, bool $standalone): ?array
    {
        if (in_array(strtolower($network), self::RESERVED_NETWORK_NAMES, true)) {
            return [
                'status' => 422,
                'message' => 'The network name is reserved by Docker. Use a different name.',
                'field' => 'network',
            ];
        }

        if (! $standalone) {
            return null;
        }

        if (! $server->isFunctional()) {
            return ['status' => 400, 'message' => 'Server is not functional.', 'field' => null];
        }

        try {
            $output = instant_remote_process(["docker network ls --format '{{.Name}}'"], $server);
        } catch (\Throwable) {
            return [
                'status' => 422,
                'message' => 'Could not read the Docker networks on the server. Check that the server is reachable and try again.',
                'field' => null,
            ];
        }

        $existingNetworks = array_map('trim', explode("\n", (string) $output));
        if (in_array($network, $existingNetworks, true)) {
            return [
                'status' => 422,
                'message' => 'A Docker network with this name already exists on the server. Use a new network name.',
                'field' => 'network',
            ];
        }

        return null;
    }

    /**
     * The default name of a destination: the server name and the network, in kebab case.
     */
    public static function defaultName(?Server $server, string $network): string
    {
        $serverName = data_get($server, 'name', new_public_id());

        return (string) str("{$serverName}-{$network}")->kebab();
    }
}
