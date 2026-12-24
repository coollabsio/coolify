<?php

use App\Models\ApplicationPreview;
use App\Models\EnvironmentVariable;
use App\Models\PrivateKey;
use App\Models\SecretManagerLink;
use Tests\Support\LaravelGoStubs\Vault;
use Tests\Support\LaravelGoWrites\Support\Calls;

/*
 * Runtime logs of an application and of its previews, without secrets.
 */

return [
    'fixtures' => function (object $f): void {
        $f->server->update(['private_key_id' => PrivateKey::factory()->create(['uuid' => 'store-key', 'team_id' => $f->team->id])->id]);
        ApplicationPreview::forceCreate(['application_id' => $f->application->id, 'pull_request_id' => 3, 'pull_request_html_url' => '']);
        foreach (['PLAIN' => ['plain-value-one', false, false], 'LOCKED' => ['locked-value-two', true, false], 'PREVIEW_ONLY' => ['preview-value-three', false, true]] as $key => [$value, $locked, $preview]) {
            EnvironmentVariable::create(['key' => $key, 'value' => $value, 'is_shown_once' => $locked, 'is_preview' => $preview, 'resourceable_type' => $f->application->getMorphClass(), 'resourceable_id' => $f->application->id]);
        }
    },
    'run' => function (object $f, Calls $call): void {
        $app = $f->application->refresh();
        $path = "/api/v1/applications/$app->uuid";
        $container = fn (string $id, string $labels = '', string $state = 'running'): string => json_encode(['ID' => $id, 'Names' => "name-$id", 'Labels' => $labels, 'State' => $state]);
        $text = "\e[32mstart\e[0m\nplain-value-one locked-value-two preview-value-three\nPASSWORD=abc https://user:pass@example.com";
        $docker = fn (string ...$containers): array => [['match' => 'docker logs', 'stdout' => $text], ['match' => 'service logs', 'stdout' => $text], ['match' => 'docker ps', 'stdout' => implode("\n", $containers)]];
        $all = $docker($container('old', 'com.docker.compose.service=db,x=y', 'exited'), $container('web', 'a,com.docker.compose.service=web'), $container('pr', 'coolify.pullRequestId=3,com.docker.compose.service=web'));

        // Access
        $call->outside($all);
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'foreign' => 404] as $role => $status) {
            $call('GET', "$path/logs", null, $status, $role);
            $call('GET', "$path/previews/3/logs", null, $status, $role);
        }
        $call('GET', '/api/v1/applications/missing/logs', null, 404);
        foreach (['x' => 422, '0' => 422, '2147483648' => 422, '9' => 404] as $id => $status) {
            $call('GET', "$path/previews/$id/logs", null, $status);
        }

        // Options
        foreach (['', '?lines=5', '?lines=all', '?lines=-1', '?lines=-2', '?lines=20000', '?lines=x', '?lines=007', '?lines=0', '?show_timestamps=true', '?show_timestamps=yes', '?show_timestamps=2',
            '?since=2h', '?until=1h30m&lines=7', '?until=1700000000.5&lines=all', '?since=2026-12-17T19:15:00Z&until=2026-12-18', '?service_name=db', '?service_name='] as $query) {
            $call('GET', "$path/logs$query");
        }
        foreach (['?since=yesterday', '?until=$(id)', "?since=1;id&until='", '?since=2026-1-1'] as $query) {
            $call('GET', "$path/logs$query", null, 422);
        }
        $call('GET', "$path/logs?service_name=none'x", null, 404);
        $call('GET', "$path/previews/3/logs");
        $call('GET', "$path/previews/3/logs?service_name=web&lines=3");
        $call('GET', "$path/previews/3/logs?service_name=db", null, 404);

        // Values that are not locked can be shown
        $app->settings->update(['redact_all_env_values_in_logs' => false]);
        $call('GET', "$path/logs");
        $call('GET', "$path/previews/3/logs");

        // Values of a secret manager
        Vault::link($app, $f->team->id);
        Vault::variables($app, ['REMOTE' => '{{vault.TOKEN}}', 'OPS' => ['value' => '{{vault.ops.TOKEN}}', 'is_preview' => true]]);
        $call->mayLog('cannot read the remote secrets');
        foreach ([Vault::replies(), Vault::refusal(), Vault::replies(['OTHER' => 'x'])] as $http) {
            $call->outside([['match' => 'docker logs', 'stdout' => 'remote-secret-one ops-secret-two {{vault.TOKEN}} plain-value-one'], ...$all], $http);
            $call('GET', "$path/logs");
            $call('GET', "$path/previews/3/logs");
        }
        $call->mayLog();
        SecretManagerLink::query()->delete();
        EnvironmentVariable::query()->whereIn('key', ['REMOTE', 'OPS'])->delete();

        // Containers
        $call->outside($docker($container('old', '', 'exited'), $container('older', '', 'exited')));
        $call('GET', "$path/logs");
        $call->outside($docker());
        $call('GET', "$path/logs", null, 400);
        $call('GET', "$path/previews/3/logs", null, 400);
        $f->server->update(['user' => 'deployer']);
        $call->outside($all);
        $call('GET', "$path/logs?until=1h&since=2h&show_timestamps=1");
        $call->mayLog('no docker');
        $call->outside([['match' => 'docker logs', 'exit_code' => 1, 'stderr' => 'no docker'], ...$all]);
        $call('GET', "$path/logs", null, 500);
    },
];
