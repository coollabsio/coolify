<?php

use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\RateLimiter;
use Tests\Support\LaravelGoWrites\Support\Calls;

/*
 * Commands of the terminal API in the containers of an application.
 */

return [
    'fixtures' => function (object $f): void {
        $key = PrivateKey::factory()->create(['team_id' => $f->team->id, 'uuid' => 'store-key', 'name' => 'Key']);
        $token = function (string $role, object $user, array $abilities, object $team, ?array $scopes = null) use ($f): void {
            $token = $user->createToken($role, $abilities, teamId: $team->id);
            if ($scopes !== null) {
                $token->accessToken->update(['scopes' => $scopes]);
            }
            $f->tokens[$role] = $token->plainTextToken;
        };
        foreach (['terminal', 'second', 'third', 'fourth'] as $role) {
            $token($role, $f->user, ['terminal'], $f->team);
        }
        $token('memberTerminal', $f->member, ['terminal'], $f->team);
        $token('grantedTerminal', $f->granted, ['terminal'], $f->team);
        $token('foreignTerminal', $f->other->user, ['terminal'], $f->other->team);
        $token('allTerminal', $f->user, ['*'], $f->team);
        $token('projectTerminal', $f->user, ['terminal'], $f->team, [['scope' => 'project', 'uuid' => $f->project->uuid]]);
        $token('elsewhereTerminal', $f->user, ['terminal'], $f->team, [['scope' => 'project', 'uuid' => $f->elsewhere->uuid]]);
        $token('serverTerminal', $f->user, ['terminal'], $f->team, [['scope' => 'server', 'uuid' => $f->server->uuid]]);
        $f->server->update(['private_key_id' => $key->id]);
        $f->deployer = Server::factory()->create(['uuid' => 'store-deployer', 'team_id' => $f->team->id, 'name' => 'deployer', 'ip' => '10.0.0.3', 'user' => 'deployer', 'private_key_id' => $key->id]);
        $f->deployer->settings->update(['is_terminal_enabled' => true]);
        $f->server->settings->update(['is_terminal_enabled' => true]);
        $f->twin = Application::factory()->create($f->location + ['uuid' => 'store-twin', 'name' => 'twin']);
        $f->twin->additional_networks()->attach($f->deployer->standaloneDockers()->firstOrFail()->id, ['server_id' => $f->deployer->id]);
        $f->twin->additional_networks()->attach($f->other->destination->id, ['server_id' => $f->other->server->id]);
    },
    'run' => function (object $f, Calls $call): void {
        $path = "/api/v1/applications/{$f->application->uuid}/exec";
        $twin = "/api/v1/applications/{$f->twin->uuid}/exec";
        $run = ['command' => 'whoami'];
        $container = fn (string $id, string $labels = '', string $state = 'running'): string => json_encode(['ID' => $id, 'Names' => "name-$id", 'Labels' => $labels, 'State' => $state]);
        $docker = fn (string ...$containers): array => ['match' => 'docker ps', 'stdout' => implode("\n", $containers)];
        $exec = ['match' => 'docker exec', 'stdout' => "root\r\n", 'stderr' => "warning\n"];

        // Access
        $call->outside(ssh: [$docker($container('web')), $exec]);
        foreach ([InstanceSettings::query(), $f->team->newQuery()->whereKey($f->team->id)] as $query) {
            $call('POST', $path, $run, 403, 'terminal');
            $query->update(['is_terminal_api_enabled' => true]);
        }
        $call('POST', $path, $run, 403, 'foreignTerminal');
        $f->other->team->newQuery()->whereKey($f->other->team->id)->update(['is_terminal_api_enabled' => true]);
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'deploy' => 403, 'root' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'memberTerminal' => 403, 'grantedTerminal' => 403,
            'foreignTerminal' => 404, 'elsewhereTerminal' => 404, 'serverTerminal' => 404] as $role => $status) {
            $call('POST', $path, $run, $status, $role);
        }
        $call('POST', "/api/v1/applications/{$f->other->application->uuid}/exec", $run, 404, 'terminal');
        $call('POST', $path, $run, 200, 'allTerminal');

        // Validation
        $call('POST', $path, null, 400, 'terminal');
        foreach ([['command' => ''], ['command' => 5], ['command' => ['id']], ['command' => "a\0b"], ['command' => str_repeat('a', 20001)], ['timeout' => 0] + $run, ['timeout' => 11] + $run, ['container' => 5] + $run,
            ['container' => str_repeat('a', 256)] + $run, ['server_uuid' => []] + $run, ['pull_request_id' => -1] + $run, ['user' => 'root'] + $run,
            ['container' => '-it'] + $run, ['container' => 'web;id'] + $run, ['container' => "a'b"] + $run] as $body) {
            $call('POST', $path, $body, 422, 'terminal');
        }

        // Commands
        $call('POST', $path, $run, 200, 'projectTerminal');
        $call('POST', $path, ['command' => " echo 'it''s' \"\$HOME\" `id` \$(id)\n; sudo id "], 200, 'second');
        $call('POST', $path, ['container' => 'name-web', 'timeout' => '3', 'server_uuid' => $f->server->uuid] + $run, 200, 'second');
        $call('POST', $path, ['container' => 'name-other'] + $run, 404, 'second');
        $call('POST', $path, ['server_uuid' => $f->deployer->uuid] + $run, 404, 'second');
        $call('POST', $path, ['container' => null, 'timeout' => null, 'server_uuid' => null, 'pull_request_id' => null] + $run, 200, 'second');
        $call->outside(ssh: [$docker($container("we'b")), ['exit_code' => 3, 'stdout' => str_repeat('é', 40000)] + $exec]);
        $call('POST', $path, $run, 200, 'second');
        $call->outside(ssh: [$docker($container('web')), ['match' => 'docker exec', 'delay_ms' => 9000]]);
        $call('POST', $path, ['timeout' => 1] + $run, 200, 'second');

        // Containers
        $call->outside(ssh: [$docker($container('web'), $container('old', '', 'exited'), $container('pr3', 'coolify.pullRequestId=3'), $container('pr4', 'coolify.pullRequestId=4')), $exec]);
        $call('POST', $path, $run, 422, 'second');
        foreach (['0' => 200, '3' => 200, '4' => 200, '5' => 404] as $id => $status) {
            $call('POST', $path, ['pull_request_id' => $id] + $run, $status, 'second');
        }
        $call('POST', $path, ['container' => 'name-pr4'] + $run, 200, 'second');
        $call('POST', $path, ['container' => 'name-old'] + $run, 404, 'second');
        $call->outside(ssh: [$docker()]);
        $call('POST', $path, $run, 404, 'second');

        // More servers
        $call->outside(ssh: [$docker($container('web')), $exec]);
        $call('POST', $twin, $run, 422, 'third');
        $call('POST', $twin, ['container' => 'name-web'] + $run, 422, 'third');
        $call('POST', $twin, ['container' => 'name-web', 'server_uuid' => $f->deployer->uuid] + $run, 200, 'third');
        $call('POST', $twin, ['server_uuid' => $f->other->server->uuid] + $run, 404, 'third');
        foreach ([['is_terminal_enabled' => false], ['is_terminal_enabled' => true, 'force_disabled' => true], ['force_disabled' => false, 'is_swarm_manager' => true]] as $settings) {
            $f->server->settings->update($settings);
            $call('POST', $path, $run, $settings === ['force_disabled' => false, 'is_swarm_manager' => true] ? 422 : 403, 'third');
            $call('POST', $twin, $run, 200, 'third');
        }
        $f->server->settings->update(['is_swarm_manager' => false]);

        // Limits
        $locks = array_map(fn (int $slot) => Cache::lock("terminal-api-exec:concurrent:team:{$f->team->id}:server:{$f->server->uuid}:$slot", 30), [1, 2, 3]);
        array_walk($locks, fn ($lock) => $lock->get());
        $call('POST', $path, $run, 429, 'fourth');
        array_walk($locks, fn ($lock) => $lock->forceRelease());
        $key = "terminal-api-exec:server:{$f->team->id}:{$f->server->uuid}";
        // The limiter of PHP keeps its counts in the memory of the test, and Go reads them from Redis. The clock moves a minute for each call.
        $hits = function (int $hits) use ($key): void {
            RateLimiter::clear($key);
            RateLimiter::increment($key, 3600, $hits);
            Cache::put($key, $hits, 3600);
            Cache::put("$key:timer", now()->getTimestamp() + 3600, 3600);
        };
        $hits(59);
        $call('POST', $path, $run, 200, 'fourth');
        $hits(60);
        $call('POST', $path, $run, 429, 'fourth');
        $hits(0);
        $call->mayLog('no docker');
        $call->outside(ssh: [['match' => 'docker ps', 'exit_code' => 1, 'stderr' => 'no docker']]);
        $call('POST', $path, $run, 500, 'fourth');
    },
];
