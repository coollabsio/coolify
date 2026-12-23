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
     * The default name of a destination: the server name and the network, in kebab case.
     */
    public static function defaultName(?Server $server, string $network): string
    {
        $serverName = data_get($server, 'name', new_public_id());

        return (string) str("{$serverName}-{$network}")->kebab();
    }
}
