<?php

use App\Models\DnsProviderZone;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Service;
use Tests\Support\LaravelGoWrites\Support\Calls;

/*
 * The DNS records of services: a new domain in a managed zone queues its record, and a removed domain queues the release.
 */
return [
    'fixtures' => function (object $f): void {
        Server::query()->where('team_id', $f->team->id)->update(['private_key_id' => PrivateKey::factory()->create(['team_id' => $f->team->id])->id]);
        foreach ([$f, $f->other] as $side) {
            $side->server->settings->forceFill(['public_ipv4' => $side === $f ? '203.0.113.10' : '203.0.113.20'])->saveQuietly();
        }
        $zone = function (object $side, string $name, array $metadata = []): DnsProviderZone {
            $token = IntegrationToken::forceCreate(['uuid' => "$side->name-$name", 'team_id' => $side->team->id, 'provider' => 'cloudflare', 'name' => $name, 'token' => 'dns-secret', 'capabilities' => ['dns'], 'metadata' => $metadata]);

            return DnsProviderZone::forceCreate(['uuid' => "$side->name-$name-zone", 'integration_token_id' => $token->id, 'provider_zone_id' => "cf-$name", 'name' => $name]);
        };
        $managed = $zone($f, 'example.com');
        $zone($f, 'manual.example', ['automatic_dns' => false]);
        $zone($f->other, 'foreign.example');

        $service = Service::forceCreate($f->location + ['uuid' => 'store-stack', 'name' => 'stack', 'server_id' => $f->server->id, 'docker_compose_raw' => "services:\n  web:\n    image: nginx:1.27\n  api:\n    image: api:1\n"]);
        $service->parse(isNew: true);
        foreach ($service->applications()->get() as $part) {
            $part->forceFill(['uuid' => "store-stack-$part->name", 'fqdn' => "https://$part->name.example.com"])->saveQuietly();
            $record = ManagedDnsRecord::forceCreate(['uuid' => "store-record-$part->name", 'team_id' => $f->team->id, 'integration_token_id' => $managed->integration_token_id, 'dns_provider_zone_id' => $managed->id, 'provider_record_id' => "cf-$part->name", 'type' => 'A', 'name' => "$part->name.example.com", 'content' => '203.0.113.10', 'owned' => true]);
            $record->addReference($part);
        }
    },
    'run' => function (object $f, Calls $call): void {
        $call->random(['name'], sameLength: false); // The generated name of a new service.
        $call->random(['value', 'real_value']);
        $url = '/api/v1/services/store-stack';
        $web = "$url/applications/store-stack-web";
        $place = ['project_uuid' => 'store-project', 'environment_name' => $f->environment->name, 'server_uuid' => 'store-server'];
        $urls = fn (?string $web, ?string $api = 'https://api.example.com'): array => ['urls' => [['name' => 'web', 'url' => $web], ['name' => 'api', 'url' => $api]]];

        // A new service
        $create = fn (string $domain, string $role = 'root', int $status = 201) => $call('POST', '/api/v1/services', ['type' => 'uptime-kuma', 'name' => 'Monitor', 'urls' => [['name' => 'uptime-kuma', 'url' => $domain]]] + $place, $status, $role);
        $create('https://status.example.com,https://www.status.example.com:8443/path');
        $create('https://granted.example.com', 'granted');
        $create('https://status.manual.example');
        $create('https://status.foreign.example');
        $create('https://status.unknown.example');

        // One part
        $call('PATCH', $web, ['description' => 'x']);
        $call('PATCH', $web, ['url' => 'https://web.example.com,https://new.example.com']);
        $call('PATCH', $web, ['url' => 'https://moved.example.com'], 200, 'granted');
        $call('PATCH', $web, ['url' => 'https://web.example.com'], 200, 'write');
        $call('PATCH', $web, ['url' => null]);

        // The whole service
        $call('PATCH', $url, $urls('https://again.example.com'));
        $call('PATCH', $url, $urls('https://api.example.com', 'https://web.example.com') + ['force_domain_override' => true]);
        $call('PATCH', $url, $urls('https://last.example.com', null), 200, 'granted');
        $call('PATCH', $url, ['docker_compose_raw' => base64_encode("services:\n  web:\n    image: nginx:1.28\n")]);
        $call('DELETE', $url);
    },
];
