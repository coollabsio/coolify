<?php

use App\Models\InstanceSettings;
use App\Models\Server;
use Illuminate\Support\Facades\RateLimiter;
use Tests\Support\LaravelGoWrites\Support\Calls;

/** Validate a server and reset its host key. */
return [
    'fixtures' => function (object $f): void {
        $token = $f->user->createToken('server', ['read', 'write'], teamId: $f->team->id);
        $token->accessToken->update(['scopes' => [['scope' => 'server', 'uuid' => $f->server->uuid]]]);
        $f->tokens['server'] = $token->plainTextToken;
        $f->second = Server::factory()->create(['uuid' => 'store-second', 'team_id' => $f->team->id, 'name' => 'second', 'ip' => '10.0.0.3', 'user' => 'deployer']);
        $f->away = Server::factory()->create(['uuid' => 'store-away', 'team_id' => $f->team->id, 'name' => 'away', 'ip' => '10.0.0.4']);
        $f->away->forceFill(['server_metadata' => ['transfer' => ['status' => 'transferred']]])->save();
    },
    'run' => function (object $f, Calls $call): void {
        $key = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIBx4cGFyaXR5LWhvc3Qta2V5LWZvci10ZXN0cy0wMDAx';
        $server = "/api/v1/servers/{$f->server->uuid}";
        foreach (['validate', 'host-key/reset'] as $action) {
            foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'scopedElsewhere' => 403, 'foreign' => 404] as $role => $status) {
                $call('POST', "$server/$action", [], $status, $role);
            }
            $call('POST', "/api/v1/servers/{$f->other->server->uuid}/$action", [], 404);
            $call('POST', "/api/v1/servers/{$f->away->uuid}/$action", [], 422);
            $call('POST', "$server/$action", '{"install":', $action === 'validate' ? 201 : 200);
            foreach (['missing', null, $f->second->uuid] as $uuid) {
                $call->withOtherUuid('POST', "$server/$action", $uuid, [], $action === 'validate' ? 201 : 200);
            }
            // A token for one server cannot reach another server of the team through the uuid of the input.
            $call->withOtherUuid('POST', "/api/v1/servers/{$f->second->uuid}/$action", $f->server->uuid, [], 403, 'server');
            $call->withOtherUuid('POST', "/api/v1/servers/{$f->second->uuid}/$action", $f->server->uuid, null, 403, 'server');
            $call->withOtherUuid('POST', "$server/$action", $f->second->uuid, [], $action === 'validate' ? 201 : 200, 'server');
            $call->withOtherUuid('POST', "$server/$action", $f->second->uuid, null, $action === 'validate' ? 201 : 200, 'server');
        }
        $call('POST', "$server/validate", null, 201, 'write');
        $call('POST', "$server/validate", null, 201, 'server');
        $call('POST', "$server/validate", ['install' => false, 'x' => 1], 201, 'write');
        $call('POST', "$server/validate", ['install' => true], 403, 'write');
        $call('POST', "$server/validate", ['install' => 1], 201);
        $call('POST', "$server/validate?install=true", null, 422);
        $call('POST', "$server/validate?install=1", null, 201);
        foreach (['yes', null, [], 2] as $install) {
            $call('POST', "$server/validate", ['install' => $install], 422);
        }

        foreach ([$key, "$key\n$key\n@revoked $key\nhost ssh-rsa AAAA", null, '', $key] as $value) {
            $call('POST', "$server/host-key/reset", ['ssh_host_key' => $value], 200, 'write');
        }
        $f->server->settings->fresh()->forceFill(['ssh_host_key_pending' => $key])->save();
        $call('POST', "$server/host-key/reset", null, 200, 'server');
        foreach (['x', 5, [], [$key], str_repeat('k', 16385)] as $value) {
            $call('POST', "$server/host-key/reset", ['ssh_host_key' => $value], $value === [] ? 422 : 422);
        }

        config()->set('constants.coolify.self_hosted', false);
        InstanceSettings::query()->update(['server_validation_max_failures_per_team' => 2]);
        RateLimiter::clear('server-validation:team:'.$f->team->id);
        RateLimiter::clear('server-validation:ip:10.0.0.1');
        $call('POST', "$server/validate", null, 201);
        $call('POST', "$server/host-key/reset", ['ssh_host_key' => 'x'], 422);
        $call('POST', "$server/validate", null, 429);
        $call('POST', "$server/host-key/reset", null, 429);
        config()->set('constants.coolify.self_hosted', true);
    },
];
