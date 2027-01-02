<?php

use App\Models\EnvironmentVariable;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Service;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoStubs\Vault;
use Tests\Support\LaravelGoWrites\Support\Calls;

/*
 * The start and the restart of a service in the request. The live jobs of deploysvc compare the start itself in detail.
 */
return [
    'fixtures' => function (object $f): void {
        $key = PrivateKey::factory()->create(['team_id' => $f->team->id])->id;
        Server::query()->where('team_id', $f->team->id)->update(['private_key_id' => $key]);
        $yaml = "services:\n  web:\n    image: nginx:1.27\n    environment:\n      - TOKEN=\${TOKEN}\n    volumes:\n      - type: bind\n        source: ./app.conf\n        target: /etc/app.conf\n        content: 'a=1'\n  db:\n    image: postgres:16\n";
        $stack = function (string $name, array $location, Server $server, string $status = 'exited') use ($yaml): Service {
            $service = Service::forceCreate($location + ['uuid' => "store-$name", 'name' => $name, 'server_id' => $server->id, 'docker_compose_raw' => $yaml]);
            $service->parse(isNew: true);
            foreach ([...$service->applications()->get(), ...$service->databases()->get()] as $part) {
                $part->forceFill(['uuid' => "store-$name-$part->name", 'status' => $status])->saveQuietly();
            }
            EnvironmentVariable::query()->where('key', 'TOKEN')->where('resourceable_type', Service::class)->where('resourceable_id', $service->id)->sole()->update(['value' => "it's a \"token\""]);

            return $service;
        };
        $stack('stack', $f->location, $f->server);
        $stack('up', $f->location, $f->server, 'running:healthy');
        $sudo = Server::factory()->create(['uuid' => 'store-sudo', 'team_id' => $f->team->id, 'name' => 'sudo', 'ip' => '10.0.1.2', 'user' => 'deployer', 'private_key_id' => $key]);
        $sudo->settings->update(['is_reachable' => true, 'is_usable' => true]);
        $stack('onsudo', ['environment_id' => $f->environment->id, 'connect_to_docker_network' => true, 'destination_type' => $f->location['destination_type'], 'destination_id' => $sudo->standaloneDockers()->sole()->id], $sudo);
    },
    'run' => function (object $f, Calls $call): void {
        $url = '/api/v1/services/store-stack';
        $finish = fn () => DB::table('activity_log')->delete();
        $files = [['match' => 'readlink -f', 'stdout' => 'OK'], ['match' => 'printf "%s:%s\n" "$i" "$state"', 'stdout' => '1:missing']];

        foreach (['start', 'restart'] as $action) {
            foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
                $call('POST', "$url/$action", null, $status, $role);
            }
            $call('POST', "/api/v1/services/missing/$action", null, 404);
            $call('POST', "/api/v1/services/other-service/$action", null, 404);

            $call->outside(ssh: $files);
            $call('POST', "$url/$action", null, 200, 'deploy');
            $call('POST', "$url/$action", null, 400); // The first start is still in the queue.
            $finish();
            $call('POST', "$url/$action?latest=1", null, 200, 'granted');
            $finish();
            $call('POST', "/api/v1/services/store-onsudo/$action", ['latest' => false]);
            $finish();
            $call->outside(ssh: [['match' => 'docker-compose.yml', 'exit_code' => 1, 'stderr' => 'No space left on device']]);
            $call->mayLog('No space left on device');
            $call('POST', "$url/$action", null, 500);
            $call->mayLog();
            $call->outside();
        }
        $call('POST', '/api/v1/services/store-up/start', null, 400);

        // Values of a secret manager
        $service = Service::query()->where('uuid', 'store-stack')->sole();
        Vault::link($service, $f->team->id);
        Vault::variables($service, ['REMOTE' => '{{vault.QUOTES}}', 'OPS' => '{{vault.ops.TOKEN}}']);
        $call->random(['config_hash']); // PHP sorts by the encrypted values, which are new in each run.
        $call->outside($files, Vault::replies());
        $call('POST', "$url/start");
        $finish();
        $call->mayLog('Could not fetch remote secrets', 'Missing secret keys');
        $call->outside($files, Vault::refusal());
        $call('POST', "$url/start", null, 500);
        $call->outside($files, Vault::replies(['OTHER' => 'x']));
        $call('POST', "$url/restart", null, 500);
        $call->mayLog();
        $call->outside(ssh: $files);
        $call('POST', '/api/v1/services/store-up/restart');
    },
];
