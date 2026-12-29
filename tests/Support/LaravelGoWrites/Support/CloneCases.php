<?php

namespace Tests\Support\LaravelGoWrites\Support;

use App\Models\DnsProviderZone;
use App\Models\IntegrationToken;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\ScheduledTask;
use App\Models\SecretManagerLink;
use App\Models\Server;
use App\Models\SwarmDocker;
use Illuminate\Database\Eloquent\Model;

/**
 * The servers, and the refusals, that a clone of each kind of resource has in common.
 */
final class CloneCases
{
    /**
     * "far-destination" and "far-swarm" are on a server with a non-root user. "builder-destination" cannot host resources.
     */
    public static function servers(object $f): Server
    {
        $server = function (string $name, array $settings = [], array $attributes = []) use ($f): Server {
            $server = Server::factory()->create($attributes + ['uuid' => "store-$name", 'team_id' => $f->team->id, 'name' => $name, 'ip' => '10.0.1.'.strlen($name)]);
            $server->settings->forceFill($settings + ['is_reachable' => true, 'is_usable' => true, 'ssh_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f'])->save();
            $server->standaloneDockers()->sole()->forceFill(['uuid' => "$name-destination"])->save();

            return $server;
        };
        $far = $server('far', ['wildcard_domain' => 'https://far.example.com', 'public_ipv4' => '203.0.113.10'], ['user' => 'deploy', 'private_key_id' => PrivateKey::factory()->create(['team_id' => $f->team->id])->id]);
        $server('builder', ['server_role' => 'build']);
        SwarmDocker::withoutEvents(fn () => SwarmDocker::forceCreate(['uuid' => 'far-swarm', 'name' => 'swarm', 'network' => 'swarm', 'server_id' => $far->id]));

        return $far;
    }

    public static function s3Storage(int $team, string $name): S3Storage
    {
        return S3Storage::withoutEvents(fn () => S3Storage::forceCreate(['uuid' => $name, 'name' => $name, 'region' => 'eu', 'key' => 'k', 'secret' => 's', 'bucket' => 'b', 'endpoint' => 'https://s3.example.com', 'team_id' => $team, 'is_usable' => true]));
    }

    /**
     * Automatic DNS for example.com, secret managers of two teams, two tasks and a tag for an application or a service.
     */
    public static function extras(object $f, Model $resource): void
    {
        $token = IntegrationToken::forceCreate(['uuid' => 'store-dns', 'team_id' => $f->team->id, 'provider' => 'cloudflare', 'name' => 'DNS', 'token' => 'secret', 'capabilities' => ['dns'], 'metadata' => ['automatic_dns' => true]]);
        DnsProviderZone::forceCreate(['uuid' => 'store-zone', 'integration_token_id' => $token->id, 'provider_zone_id' => 'zone', 'name' => 'example.com']);
        foreach (['default' => $f->team, 'second' => $f->team, 'foreign' => $f->other->team] as $name => $team) {
            $vault = IntegrationToken::forceCreate(['uuid' => "vault-$name", 'team_id' => $team->id, 'provider' => 'vault', 'name' => $name, 'token' => 'secret', 'capabilities' => ['secrets']]);
            $resource->secretManagerLinks()->save(new SecretManagerLink(['name' => $name, 'integration_token_id' => $vault->id, 'settings' => ['mount' => 'kv', 'path' => "apps/$name", 'nested' => []]]));
        }
        foreach (['zeta', 'alpha'] as $name) {
            ScheduledTask::create(['uuid' => "task-$name", 'name' => $name, 'command' => 'php artisan x', 'frequency' => '0 * * * *', 'enabled' => $name === 'alpha', 'container' => 'web', 'team_id' => $f->team->id, $resource->getForeignKey() => $resource->id]);
        }
        $resource->tags()->attach($f->tag->id);
    }

    public static function refusals(Calls $call, string $kind): void
    {
        $url = "/api/v1/{$kind}s/store-$kind/clone";
        $here = ['destination_uuid' => 'store-destination'];
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'instance' => 404, 'scopedElsewhere' => 404] as $role => $status) {
            $call('POST', $url, $here, $status, $role);
        }
        $call('POST', $url, $here, $kind === 'application' ? 403 : 404, 'scopedResource');
        $call('POST', $url, $here + ['clone_volumes' => true], 403, 'write');
        $call('POST', "/api/v1/{$kind}s/other-$kind/clone", $here, 404);
        $call('POST', "/api/v1/{$kind}s/missing/clone", $here, 404);
        $call('POST', "/api/v1/{$kind}s/missing/clone", [], 400);
        $call('POST', $url, null, 400);
        $call('POST', $url, '{"destination_uuid"', 400);
        foreach ([['name' => 'x'], ['destination_uuid' => 5], ['destination_uuid' => ''], $here + ['name' => 'a'], $here + ['name' => '<b>name</b>'], $here + ['name' => str_repeat('a', 256)], $here + ['name' => 5], $here + ['clone_volumes' => 'yes'], $here + ['x' => 1, 'environment_uuid' => 'y']] as $body) {
            $call('POST', $url, $body, 422);
        }
        foreach (['missing', 'other-destination', 'builder-destination'] as $destination) {
            $call('POST', $url, ['destination_uuid' => $destination], 404);
        }
        $call('POST', $url, ['destination_uuid' => 'far-destination'], 403, 'granted');
    }
}
