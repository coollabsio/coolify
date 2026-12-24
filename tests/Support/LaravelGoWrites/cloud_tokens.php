<?php

use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use Tests\Support\LaravelGoWrites\Support\Calls;

return [
    'fixtures' => function (object $f): void {
        foreach ([$f, $f->other] as $side) {
            foreach (['hetzner', 'digitalocean', 'vultr', 'hostinger', 'unknown'] as $provider) {
                $side->{$provider} = CloudProviderToken::forceCreate(['uuid' => "$side->name-$provider", 'team_id' => $side->team->id, 'provider' => $provider, 'token' => "$side->name-secret", 'name' => $provider]);
            }
            $side->script = CloudInitScript::forceCreate(['uuid' => "$side->name-script", 'team_id' => $side->team->id, 'name' => 'Setup', 'script' => "#!/bin/sh\necho hi"]);
        }
        $f->tokens['sensitive'] = $f->user->createToken('sensitive', ['read', 'write', 'read:sensitive'], teamId: $f->team->id)->plainTextToken;
        // A deleted server keeps its token until the delete at the provider is done.
        $f->server->forceFill(['cloud_provider_token_id' => $f->vultr->id])->saveQuietly();
        $f->server->replicate()->forceFill(['uuid' => 'store-gone', 'ip' => '10.0.0.9', 'cloud_provider_token_id' => $f->hostinger->id, 'deleted_at' => now()])->saveQuietly();
    },
    'run' => function (object $f, Calls $call): void {
        $valid = [
            ['match' => 'https://api.hetzner.cloud/v1/servers', 'body' => ['servers' => []]],
            ['match' => 'https://api.digitalocean.com/v2/account', 'body' => ['account' => []]],
            ['match' => 'https://api.vultr.com/v2/account', 'body' => ['account' => []]],
            ['match' => 'https://developers.hostinger.com/api/vps/v1/virtual-machines', 'body' => []],
        ];
        $token = "/api/v1/cloud-tokens/{$f->hetzner->uuid}";
        $foreign = "/api/v1/cloud-tokens/{$f->other->hetzner->uuid}";
        $new = ['provider' => 'hetzner', 'token' => ' new-secret ', 'name' => ' <b>Cloud</b> '];

        // Access
        $call->outside(http: $valid);
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403] as $role => $status) {
            $call('POST', '/api/v1/cloud-tokens', $new, $status, $role);
            $call('PATCH', $token, ['name' => 'x'], $status, $role);
            $call('DELETE', $token, null, $status, $role);
            $call('POST', "$token/validate", null, $status, $role);
        }
        $call('DELETE', $token, null, 403, 'write');
        foreach (['PATCH' => [$foreign, ['name' => 'x']], 'DELETE' => [$foreign, null], 'POST' => ["$foreign/validate", null]] as $method => [$path, $body]) {
            $call($method, $path, $body, 404);
        }

        // Validation
        foreach ([['x' => 1], ['provider' => 'aws', 'token' => 5, 'name' => []], ['provider' => ['hetzner'], 'token' => ' ', 'name' => str_repeat('ü', 256)], $new + ['uuid' => 'x', 'team_id' => 0]] as $body) {
            $call('POST', '/api/v1/cloud-tokens', $body, 422);
            $call('PATCH', $token, $body, 422);
        }
        foreach (['{"name":', null, '[]'] as $body) {
            $call('POST', '/api/v1/cloud-tokens', $body, 400);
            $call('PATCH', $token, $body, 400);
        }
        $call('POST', '/api/v1/cloud-tokens?name=query', ['provider' => 'hetzner', 'token' => 'x'], 422);
        $call('PATCH', "$token?provider=vultr", ['name' => 'Named']);

        // The provider decides whether a token is stored.
        foreach (['hetzner', 'digitalocean', 'vultr', 'hostinger'] as $provider) {
            $call->outside(http: $valid);
            $call('POST', '/api/v1/cloud-tokens', ['provider' => $provider] + $new, 201, 'write');
            $call('POST', "/api/v1/cloud-tokens/{$f->{$provider}->uuid}/validate", null, 200, 'write');
            $call->outside(http: [['match' => 'GET', 'status' => 401, 'body' => ['message' => 'no']]]);
            $call('POST', '/api/v1/cloud-tokens', ['provider' => $provider] + $new, 400);
            $call('POST', "/api/v1/cloud-tokens/{$f->{$provider}->uuid}/validate");
        }
        foreach (['connect', 'timeout'] as $error) {
            $call->outside(http: [['match' => 'GET', 'error' => $error]]);
            $call('POST', '/api/v1/cloud-tokens', $new, 400);
            $call('POST', "$token/validate");
        }
        $call('POST', "/api/v1/cloud-tokens/{$f->unknown->uuid}/validate");

        // Changes
        $call('PATCH', $token, ['name' => 'Named']);
        $call('PATCH', $token, ['name' => 'Größe "1" & 日本/2'], 200, 'write');
        $call('DELETE', "/api/v1/cloud-tokens/{$f->vultr->uuid}", null, 400);
        $call('DELETE', "/api/v1/cloud-tokens/{$f->hostinger->uuid}", null, 400);
        $call('DELETE', $token);
        $call('DELETE', $token, null, 404);

        // Cloud-init scripts
        $script = "/api/v1/cloud-init-scripts/{$f->script->uuid}";
        $foreignScript = "/api/v1/cloud-init-scripts/{$f->other->script->uuid}";
        $config = ['name' => ' Base ', 'script' => "#cloud-config\npackages:\n  - curl\n"];
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403] as $role => $status) {
            $call('POST', '/api/v1/cloud-init-scripts', $config, $status, $role);
            $call('PATCH', $script, $config, $status, $role);
            $call('DELETE', $script, null, $status, $role);
        }
        $call('PATCH', $foreignScript, $config, 404);
        $call('DELETE', $foreignScript, null, 404);
        $call('PATCH', $foreignScript, ['x' => 1], 404);
        foreach ([['x' => 1], ['name' => '', 'script' => null], ['name' => 5, 'script' => 5], ['name' => str_repeat('a', 256), 'script' => null], $config + ['team_id' => 0]] as $body) {
            $call('POST', '/api/v1/cloud-init-scripts', $body, 422);
            $call('PATCH', $script, $body, 422);
        }
        foreach (['{"name":', null, '{}'] as $body) {
            $call('POST', '/api/v1/cloud-init-scripts', $body, 400);
            $call('PATCH', $script, $body, 400);
        }
        foreach ([
            "#cloud-config\npackages:\n  - curl\n bad", "#cloud-config\nusers: [a", "packages:\n\t- curl", 'a: b: c', "key: 'open", "a: 1\na: 2", '%', 'a: *missing', "a: !!binary x\nb: @x",
        ] as $broken) {
            $call('POST', '/api/v1/cloud-init-scripts', ['name' => 'Broken', 'script' => $broken], 422);
        }
        foreach (["#cloud-config\n#cloud-config\na: 1", '#!/bin/bash', "a: 1\nb: [x, y]", 'plain text', '0', '#cloud-config', "#cloud-config runcmd: x\ntag: !custom 1"] as $i => $good) {
            $call('POST', '/api/v1/cloud-init-scripts', ['name' => "Good $i", 'script' => $good], str_contains($good, '!custom') ? 422 : 201);
        }
        $uuid = $call('POST', '/api/v1/cloud-init-scripts', $config, 201, 'write')['uuid'];
        $call('POST', '/api/v1/cloud-init-scripts', $config, 201, 'sensitive');
        $call('PATCH', "/api/v1/cloud-init-scripts/$uuid", ['script' => "#!/bin/sh\n"], 200, 'sensitive');
        $call('PATCH', "/api/v1/cloud-init-scripts/$uuid", ['script' => '#!/bin/sh', 'name' => 'Größe & 日本/2'], 200, 'write');
        $call('PATCH', "/api/v1/cloud-init-scripts/$uuid?name=Query", ['name' => 'Body']);
        $call('PATCH', "/api/v1/cloud-init-scripts/$uuid?name=Query", ['script' => '#!/bin/sh']);
        $call('DELETE', "/api/v1/cloud-init-scripts/$uuid", null, 403, 'write');
        $call('DELETE', "/api/v1/cloud-init-scripts/$uuid");
        $call('DELETE', "/api/v1/cloud-init-scripts/$uuid", null, 404);
    },
];
