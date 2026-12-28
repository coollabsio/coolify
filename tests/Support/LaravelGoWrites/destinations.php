<?php

use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use Tests\Support\LaravelGoWrites\Support\Calls;

/** Docker networks of a server. */
return [
    'fixtures' => function (object $f): void {
        $token = $f->user->createToken('server', ['read', 'write', 'delete'], teamId: $f->team->id);
        $token->accessToken->update(['scopes' => [['scope' => 'server', 'uuid' => $f->server->uuid]]]);
        $f->tokens['server'] = $token->plainTextToken;
        PrivateKey::factory()->create(['team_id' => $f->team->id, 'uuid' => 'store-key', 'name' => 'Key']);
        $create = function (string $name, string $ip, array $settings, array $more = []) use ($f): Server {
            $server = Server::factory()->create($more + ['uuid' => "store-$name", 'team_id' => $f->team->id, 'name' => $name, 'ip' => $ip]);
            $server->settings->update($settings);

            return $server;
        };
        $ready = ['is_reachable' => true, 'is_usable' => true];
        $f->deployer = $create('deployer', '10.0.0.3', $ready, ['user' => 'deployer']);
        $f->broken = $create('broken', '10.0.0.4', ['is_reachable' => false]);
        $f->swarm = $create('swarm', '10.0.0.5', $ready + ['is_swarm_manager' => true]);
        foreach (['store' => $f->swarm, 'other' => null] as $name => $server) {
            if ($server) {
                SwarmDocker::forceCreate(['uuid' => "$name-swarm-network", 'name' => 'swarm', 'network' => 'overlay', 'server_id' => $server->id]);
            }
        }
        StandaloneDocker::forceCreate(['uuid' => 'store-deployer-network', 'name' => 'apps', 'network' => 'apps', 'server_id' => $f->deployer->id]);
        StandaloneDocker::forceCreate(['uuid' => 'store-failing-network', 'name' => 'failing', 'network' => 'failing', 'server_id' => $f->server->id]);
    },
    'run' => function (object $f, Calls $call): void {
        $of = fn (Server $server): string => "/api/v1/servers/$server->uuid/destinations";
        $main = "/api/v1/destinations/{$f->destination->uuid}";
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'foreign' => 404] as $role => $status) {
            $call('POST', $of($f->server), ['network' => 'fresh'], $status, $role);
            $call('PATCH', $main, ['name' => 'fresh'], $status, $role);
            $call('DELETE', $main, null, $status, $role);
        }
        $call('PATCH', $main, ['name' => 'fresh'], 403, 'server');
        $call('DELETE', $main, null, 403, 'write');
        $call('POST', $of($f->other->server), ['network' => 'fresh'], 404);
        $call('PATCH', "/api/v1/destinations/{$f->other->destination->uuid}", ['name' => 'fresh'], 404);
        $call('DELETE', "/api/v1/destinations/{$f->other->destination->uuid}", null, 404);

        foreach ([['name' => 'x'], ['network' => null], ['network' => 5], ['network' => '-a'], ['network' => 'a b'], ['network' => 'a$(id)'], ['network' => "a\nb"], ['network' => str_repeat('a', 256)], ['network' => 'Bridge'], ['network' => 'host'],
            ['network' => 'ok', 'type' => 'x'], ['network' => 'ok', 'type' => 'swarm'], ['network' => 'ok', 'type' => null], ['network' => 'ok', 'name' => 5], ['network' => 'ok', 'server_id' => 0, 'x' => 1]] as $body) {
            $call('POST', $of($f->server), $body, 422);
        }
        $call('POST', $of($f->server), [], 400);
        foreach ([['name' => null], ['name' => ''], ['name' => 5], ['name' => str_repeat('n', 256)], ['network' => 'x'], ['name' => 'x', 'network' => 'y']] as $body) {
            $call('PATCH', $main, $body, 422);
        }
        $call('POST', $of($f->server), ['network' => 'coolify'], 409);
        $call('POST', $of($f->broken), ['network' => 'fresh'], 400);

        // The model event connects the proxy only outside unit tests.
        app()->instance('env', 'production');
        $networks = ['match' => 'docker network ls', 'stdout' => "bridge\nused \nhost\n"];
        $call->outside(ssh: [$networks]);
        $call('POST', $of($f->server), ['network' => 'used'], 422);
        $call('POST', $of($f->server), ['network' => 'fresh'], 201, 'server');
        $call('POST', $of($f->server), ['network' => 'fresh_2', 'name' => '<b>Second</b> network', 'type' => 'standalone'], 201, 'write');
        $call('POST', $of($f->deployer), ['network' => 'fresh', 'name' => ''], 201);
        $call->outside(ssh: [$networks, ['match' => 'docker network inspect', 'exit_code' => 1, 'stderr' => 'no']]);
        $call('POST', $of($f->deployer), ['network' => 'fresh_3'], 201);
        $call->outside(ssh: [['match' => 'docker network ls', 'exit_code' => 1, 'stderr' => 'Cannot connect to the Docker daemon']]);
        $call('POST', $of($f->server), ['network' => 'fresh_4'], 422);
        $call('POST', $of($f->swarm), ['network' => 'fresh'], 201);
        $call('POST', $of($f->swarm), ['network' => 'fresh'], 409);
        $call('POST', $of($f->swarm), ['network' => 'other', 'type' => 'standalone'], 422);
        app()->instance('env', 'testing');

        $call('PATCH', $main, ['name' => ' <b>Main</b> '], 200, 'write');
        $call('PATCH', $main, ['name' => 'Main']);
        $call('PATCH', '/api/v1/destinations/store-swarm-network', ['name' => 'Overlay']);

        $call('DELETE', $main, null, 409);
        $call->outside(ssh: [['match' => 'disconnect', 'exit_code' => 1, 'stderr' => 'is not connected']]);
        $call->differs('ssh'); // An intended difference: Go also accepts the second line that Docker 28 prints for a network that is gone.
        $call('DELETE', '/api/v1/destinations/store-deployer-network');
        $call('DELETE', '/api/v1/destinations/store-deployer-network', null, 404);
        $call('DELETE', '/api/v1/destinations/store-swarm-network');
    },
];
