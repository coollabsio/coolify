<?php

use App\Models\EnvironmentVariable;
use App\Models\PrivateKey;
use App\Models\SecretManagerLink;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use Tests\Support\LaravelGoStubs\Vault;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Mcp;

/*
 * The MCP tool get_logs, without secrets.
 */
return [
    'fixtures' => function (object $f): void {
        Mcp::fixtures($f);
        $f->server->update(['private_key_id' => PrivateKey::factory()->create(['uuid' => 'store-key', 'team_id' => $f->team->id])->id]);
        foreach ([$f->application, $f->service, $f->database] as $resource) {
            foreach (['PLAIN' => 'plain-value-one', 'LOCKED' => 'locked-value-two'] as $key => $value) {
                EnvironmentVariable::create(['key' => $key, 'value' => $value, 'is_shown_once' => $key === 'LOCKED', 'resourceable_type' => $resource->getMorphClass(), 'resourceable_id' => $resource->id]);
            }
        }
    },
    'run' => function (object $f, Calls $call): void {
        $mcp = new Mcp($call);
        $container = fn (string $id, string $labels = '', string $state = 'running'): string => json_encode(['ID' => $id, 'Names' => "name-$id", 'Labels' => $labels, 'State' => $state]);
        $lines = implode("\n", array_map(fn (int $i): string => "2026-01-02T03:04:0$i.123456789Z line $i plain-value-one locked-value-two", range(1, 5)))."\nPASSWORD=abc https://user:pass@example.com \e[32mgreen\e[0m\n";
        $docker = fn (string ...$containers): array => [['match' => 'docker logs', 'stdout' => $lines], ['match' => 'docker ps', 'stdout' => implode("\n", $containers)],
            ['match' => 'docker inspect', 'stdout' => json_encode(['Id' => 'x', 'State' => ['Status' => 'running', 'Running' => true], 'Config' => ['Labels' => (object) []]])]];
        $app = ['resource' => 'application', 'uuid' => 'store-application'];

        // Refused
        foreach (['read', 'write', 'deploy', 'granted'] as $role) {
            $mcp->rpc('tools/call', ['name' => 'get_logs', 'arguments' => $app], 400, $role);
        }
        $mcp->error('get_logs', [], 'resource must be one of');
        $mcp->error('get_logs', ['resource' => 'application'], 'uuid argument is required.');
        $mcp->error('get_logs', $app + ['service_name' => ''], 'service_name must be');
        $mcp->error('get_logs', $app + ['service_name' => 5], 'service_name must be');
        $mcp->error('get_logs', ['resource' => 'service', 'uuid' => 'store-service', 'service_name' => 'x'], 'service_name is only supported');
        foreach (['application', 'database', 'service', 'service_application', 'service_database'] as $resource) {
            $mcp->error('get_logs', ['resource' => $resource, 'uuid' => 'missing'], 'not found');
        }
        $mcp->error('get_logs', $app, 'not found', 'foreign');

        // Before a connection
        $f->server->settings->update(['is_reachable' => false]);
        foreach (['application', 'database', 'service'] as $resource) {
            $mcp->ok('get_logs', ['resource' => $resource, 'uuid' => "store-$resource"]);
        }
        $f->server->settings->update(['is_reachable' => true]);

        // One container
        $call->outside($docker($container('old', 'com.docker.compose.service=db', 'exited'), $container('web', 'com.docker.compose.service=web')));
        foreach (['root', 'reader'] as $role) {
            $mcp->ok('get_logs', $app, $role);
            $mcp->ok('get_logs', ['resource' => 'database', 'uuid' => 'store-database'], $role);
        }
        foreach ([['lines' => 3], ['lines' => 4, 'show_timestamps' => true], ['lines' => 0], ['lines' => 9999], ['lines' => 'all'], ['lines' => '5'], ['lines' => -1], ['show_timestamps' => 'yes'],
            ['since' => '2h'], ['until' => '2026-01-02T03:04:05Z', 'since' => '1700000000'], ['service_name' => 'web'], ['service_name' => 'nothing']] as $arguments) {
            $mcp->ok('get_logs', $app + $arguments);
        }
        $mcp->error('get_logs', $app + ['since' => 'yesterday'], 'since');
        $mcp->error('get_logs', $app + ['since' => 1700000000], 'since');
        $mcp->error('get_logs', $app + ['until' => ['x']], 'until');
        $f->application->update(['build_pack' => 'dockercompose']);
        $mcp->ok('get_logs', $app);
        $mcp->ok('get_logs', $app + ['service_name' => 'db']);
        $f->application->update(['build_pack' => 'nixpacks']);
        $call->outside($docker($container('a', '', 'exited'), $container('b', '', 'exited')));
        $mcp->ok('get_logs', $app);

        // Values of a secret manager, also when it does not answer
        Vault::link($f->application, $f->team->id);
        Vault::variables($f->application, ['REMOTE' => '{{vault.TOKEN}}', 'OPS' => ['value' => '{{vault.ops.TOKEN}}', 'is_preview' => true]]);
        $call->mayLog('cannot read the remote secrets');
        foreach ([Vault::replies(), Vault::refusal(), Vault::replies(['OTHER' => 'x'])] as $http) {
            $call->outside([['match' => 'docker logs', 'stdout' => 'remote-secret-one ops-secret-two {{vault.TOKEN}} plain-value-one'], ...$docker($container('web'))], $http);
            $mcp->ok('get_logs', $app);
        }
        $call->mayLog();
        SecretManagerLink::query()->delete();
        EnvironmentVariable::query()->whereIn('key', ['REMOTE', 'OPS'])->delete();
        $call->outside($docker($container('web')));

        // A service and its parts
        $mcp->ok('get_logs', ['resource' => 'service', 'uuid' => 'store-service']);
        ServiceApplication::forceCreate(['uuid' => 'store-part', 'name' => 'api', 'service_id' => $f->service->id, 'status' => 'running:healthy']);
        $mcp->ok('get_logs', ['resource' => 'service', 'uuid' => 'store-service']);
        ServiceDatabase::forceCreate(['uuid' => 'store-part-db', 'name' => 'db', 'service_id' => $f->service->id, 'status' => 'running:healthy']);
        $mcp->ok('get_logs', ['resource' => 'service', 'uuid' => 'store-service']);
        foreach (['service_application' => 'store-part', 'service_database' => 'store-part-db'] as $resource => $uuid) {
            $mcp->ok('get_logs', compact('resource', 'uuid'));
            $mcp->ok('get_logs', compact('resource', 'uuid') + ['parent_uuid' => 'store-service', 'lines' => 2]);
            $mcp->error('get_logs', compact('resource', 'uuid') + ['parent_uuid' => 'other-service'], 'not found');
            $mcp->error('get_logs', compact('resource', 'uuid'), 'not found', 'foreign');
        }

        // Nothing to read
        $call->outside([['match' => 'docker logs', 'stdout' => ''], ...$docker($container('web'))]);
        $mcp->ok('get_logs', $app);
        $call->outside([['match' => 'docker logs', 'exit_code' => 1, 'stderr' => 'no docker plain-value-one'], ...$docker($container('web'))]);
        foreach (['application', 'database'] as $resource) {
            $mcp->ok('get_logs', ['resource' => $resource, 'uuid' => "store-$resource"]);
        }
        $call->outside([['match' => 'docker inspect', 'exit_code' => 1, 'stderr' => 'No such object'], ['match' => 'docker ps', 'stdout' => '']]);
        foreach (['application', 'database', 'service_application'] as $resource) {
            $mcp->ok('get_logs', ['resource' => $resource, 'uuid' => $resource === 'service_application' ? 'store-part' : "store-$resource"]);
        }
        $f->server->update(['user' => 'deployer']);
        $call->outside($docker($container('web')));
        $mcp->ok('get_logs', $app + ['lines' => 2]);
        $mcp->ok('get_logs', ['resource' => 'database', 'uuid' => 'store-database']);
    },
];
