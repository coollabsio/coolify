<?php

use App\Models\EnvironmentVariable;
use App\Models\PrivateKey;
use Tests\Support\LaravelGoWrites\Support\Calls;

return [
    'fixtures' => function (object $f): void {
        $f->server->update(['private_key_id' => PrivateKey::factory()->create(['uuid' => 'store-key', 'team_id' => $f->team->id])->id]);
        $f->database->update(['postgres_password' => 'the-own-password']);
        EnvironmentVariable::create(['key' => 'PLAIN', 'value' => 'plain-value-one', 'resourceable_type' => $f->database->getMorphClass(), 'resourceable_id' => $f->database->id]);
    },
    'run' => function (object $f, Calls $call): void {
        $path = "/api/v1/databases/{$f->database->uuid}/logs";
        $docker = fn (string ...$lines): array => [['match' => 'docker logs', 'stdout' => "\e[32mstart\e[0m\nplain-value-one the-own-password\nPASSWORD=abc https://user:pass@example.com"], ['match' => 'docker ps', 'stdout' => implode("\n", $lines)]];
        $call->outside($docker('{"ID":"one","Names":"x"}', '{"ID":"two","Names":"y"}'));

        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'foreign' => 404] as $role => $status) {
            $call('GET', $path, null, $status, $role);
        }
        $call('GET', '/api/v1/databases/missing/logs', null, 404);
        $call->withOtherUuid('GET', $path, 'missing', null);
        foreach (['', '?lines=5', '?lines=all', '?lines=20000', '?lines=x', '?show_timestamps=1', '?since=2h', '?until=1h30m&lines=7'] as $query) {
            $call('GET', $path.$query);
        }
        $call('GET', "$path?since=$(id)", null, 422);
        $call('GET', "$path?until=yesterday", null, 422);
        $f->database->update(['redact_all_env_values_in_logs' => false]);
        $call('GET', $path);
        $f->server->update(['user' => 'ubuntu']);
        $call('GET', "$path?since=2h");

        $call->outside($docker(''));
        $call('GET', "$path?since=yesterday", null, 400);
        // An intended difference: Go finds the containers next to a line that is no JSON.
        $call->outside($docker('not JSON'));
        $call('GET', $path, null, 400);
        $f->server->settings()->update(['is_swarm_manager' => true]);
        $call('GET', $path, null, 400);
    },
];
