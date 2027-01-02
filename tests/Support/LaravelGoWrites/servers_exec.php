<?php

use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\RateLimiter;
use Tests\Support\LaravelGoWrites\Support\Calls;

/** Commands of the terminal API. */
return [
    'fixtures' => function (object $f): void {
        PrivateKey::factory()->create(['team_id' => $f->team->id, 'uuid' => 'store-key', 'name' => 'Key']);
        $token = function (string $role, object $user, array $abilities, object $team, ?array $scopes = null) use ($f): void {
            $token = $user->createToken($role, $abilities, teamId: $team->id);
            if ($scopes !== null) {
                $token->accessToken->update(['scopes' => $scopes]);
            }
            $f->tokens[$role] = $token->plainTextToken;
        };
        $token('terminal', $f->user, ['terminal'], $f->team);
        $token('fast', $f->user, ['terminal'], $f->team);
        $token('memberTerminal', $f->member, ['terminal'], $f->team);
        $token('foreignTerminal', $f->other->user, ['terminal'], $f->other->team);
        $token('serverTerminal', $f->user, ['terminal'], $f->team, [['scope' => 'server', 'uuid' => $f->server->uuid]]);
        $token('projectTerminal', $f->user, ['terminal'], $f->team, [['scope' => 'project', 'uuid' => $f->elsewhere->uuid]]);
        $f->deployer = Server::factory()->create(['uuid' => 'store-deployer', 'team_id' => $f->team->id, 'name' => 'deployer', 'ip' => '10.0.0.3', 'user' => 'deployer', 'port' => 2222]);
        $f->off = Server::factory()->create(['uuid' => 'store-off', 'team_id' => $f->team->id, 'name' => 'off', 'ip' => '10.0.0.4']);
        $f->off->settings->update(['is_terminal_enabled' => false]);
        $f->disabled = Server::factory()->create(['uuid' => 'store-disabled', 'team_id' => $f->team->id, 'name' => 'disabled', 'ip' => '10.0.0.5']);
        $f->disabled->settings->update(['force_disabled' => true]);
        $f->away = Server::factory()->create(['uuid' => 'store-away', 'team_id' => $f->team->id, 'name' => 'away', 'ip' => '10.0.0.6']);
        $f->away->forceFill(['server_metadata' => ['transfer' => ['status' => 'transferred']]])->save();
        foreach ([$f->server, $f->deployer] as $server) {
            $server->settings->update(['is_terminal_enabled' => true]);
        }
    },
    'run' => function (object $f, Calls $call): void {
        $exec = fn (Server $server): string => "/api/v1/servers/$server->uuid/exec";
        $server = $exec($f->server);
        $run = ['command' => 'whoami'];
        foreach ([InstanceSettings::query(), $f->team->newQuery()->whereKey($f->team->id)] as $query) {
            $call('POST', $server, $run, 403, 'terminal');
            $query->update(['is_terminal_api_enabled' => true]);
        }
        $call('POST', $server, $run, 403, 'foreignTerminal');
        $f->other->team->newQuery()->whereKey($f->other->team->id)->update(['is_terminal_api_enabled' => true]);

        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'root' => 403, 'member' => 403, 'memberTerminal' => 403, 'granted' => 403, 'projectTerminal' => 403, 'foreignTerminal' => 404] as $role => $status) {
            $call('POST', $server, $run, $status, $role);
        }
        $call('POST', $exec($f->deployer), $run, 403, 'serverTerminal');
        $call('POST', "$server?uuid={$f->deployer->uuid}", $run, 422, 'serverTerminal');
        $call('POST', $exec($f->other->server), $run, 404, 'terminal');
        foreach ([$f->off, $f->disabled, $f->away] as $refused) {
            $call('POST', $exec($refused), $run, 403, 'terminal');
        }
        $call('POST', $server, [], 400, 'terminal');
        foreach ([['command' => ''], ['command' => 5], ['command' => ['id']], ['command' => "a\0b"], ['command' => str_repeat('a', 20001)], ['timeout' => 0] + $run, ['timeout' => 11] + $run, ['timeout' => 'x'] + $run, ['user' => 'root'] + $run] as $body) {
            $call('POST', $server, $body, 422, 'terminal');
        }

        $call->outside(ssh: [['match' => 'whoami', 'stdout' => "root\r\n\n", 'stderr' => "warning\n"]]);
        $call('POST', $server, $run, 200, 'serverTerminal');
        $call('POST', $exec($f->deployer), ['command' => " whoami; echo 'it''s' \"\$HOME\"\nsudo id "], 200, 'fast');
        $call->outside(ssh: [['match' => 'whoami', 'exit_code' => 3, 'stdout' => str_repeat('é', 40000), 'stderr' => str_repeat('a', 65536)."\n"]]);
        $call('POST', $server, ['timeout' => '3'] + $run, 200, 'fast');
        $call->outside(ssh: [['match' => 'whoami', 'exit_code' => 124, 'stdout' => '0', 'stderr' => str_repeat('a', 65537)]]);
        $call('POST', $server, ['timeout' => null] + $run, 200, 'fast');
        $call->outside(ssh: [['match' => 'whoami', 'delay_ms' => 9000]]);
        $call('POST', $server, ['timeout' => 1] + $run, 200, 'fast');
        $call->outside();

        // Limits: three commands at the same time and 60 in a minute for a server, 30 in a minute for a token
        $locks = array_map(fn (int $slot) => Cache::lock("terminal-api-exec:concurrent:team:{$f->team->id}:server:{$f->server->uuid}:$slot", 30), [1, 2, 3]);
        array_walk($locks, fn ($lock) => $lock->get());
        $call('POST', $server, $run, 429, 'fast');
        $locks[1]->release();
        $call('POST', $server, $run, 200, 'fast');
        array_walk($locks, fn ($lock) => $lock->forceRelease());
        $key = "terminal-api-exec:server:{$f->team->id}:{$f->server->uuid}";
        // PHP counts in the array store of the tests, and Go in Redis. The clock moves a minute for each call.
        RateLimiter::clear($key);
        RateLimiter::increment($key, 3600, 60);
        Cache::put($key, 60, 3600);
        Cache::put("$key:timer", now()->getTimestamp() + 3600, 3600);
        $call('POST', $server, $run, 429, 'fast');
        RateLimiter::clear($key);
    },
];
