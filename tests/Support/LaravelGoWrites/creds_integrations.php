<?php

use App\Models\DnsProviderZone;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Calls;

return [
    'fixtures' => function (object $f): void {
        $token = fn (string $uuid, string $provider, ?array $metadata = null, ?array $capabilities = ['secrets'], ?object $side = null) => IntegrationToken::forceCreate(['uuid' => $uuid, 'team_id' => ($side ?? $f)->team->id,
            'provider' => $provider, 'name' => $uuid, 'token' => $provider === 'doppler' ? 'dp.st.stored' : 'stored-secret', 'capabilities' => $capabilities, 'metadata' => $metadata]);
        $f->cloudflare = $token('store-cloudflare', 'cloudflare', ['zones_synced_at' => '2026-01-01T00:00:00+00:00', 'proxied_dns' => true], ['dns']);
        $token('store-hetzner', 'hetzner', ['automatic_dns' => false], ['dns']);
        $token('store-ocean', 'digitalocean', null, ['dns']);
        $token('store-doppler', 'doppler');
        $f->infisical = $token('store-infisical', 'infisical', ['base_url' => 'https://app.infisical.com', 'client_id' => 'client', 'timeout' => 7]);
        $token('store-vault', 'vault', ['base_url' => 'https://user:pass@vault.example.com:8200/v?x=1', 'namespace' => 'team', 'old' => 'kept']);
        $token('other-cloudflare', 'cloudflare', null, ['dns'], $f->other);
        $f->zones = [];
        foreach (['used', 'gone', 'kept'] as $zone) {
            $f->zones[$zone] = DnsProviderZone::forceCreate(['uuid' => "store-zone-$zone", 'integration_token_id' => $f->cloudflare->id, 'provider_zone_id' => "zone-$zone", 'name' => "$zone.example"]);
        }
    },
    'run' => function (object $f, Calls $call): void {
        $path = '/api/v1/security/integration-tokens';
        $valid = ['provider' => 'doppler', 'name' => 'Doppler', 'token' => 'dp.st.secret'];
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'scopedResource' => 403] as $role => $status) {
            $call('POST', $path, $valid, $status, $role);
            $call('PATCH', "$path/store-doppler", ['name' => 'x'], $status, $role);
            $call('POST', "$path/store-cloudflare/sync-zones", null, $status, $role);
        }

        // Validation
        $call('POST', $path, null, 400);
        $call('POST', $path, ['extra' => 1], 422);
        $call('POST', "$path?name=query", ['provider' => 'doppler', 'token' => 'dp.sa.x'], 422);
        foreach (['cloudflare', 'hetzner', 'digitalocean', 'doppler', 'infisical', 'vault', 'other', 5, null] as $provider) {
            foreach ([
                [], ['name' => str_repeat('a', 256), 'token' => ['x'], 'capabilities' => []], ['name' => 5, 'token' => 'x', 'capabilities' => 'dns', 'metadata' => 'x', 'automatic_dns' => 'x', 'proxied_dns' => null],
                ['name' => 'n', 'token' => 't', 'capabilities' => ['tunnel', 'secrets', null, 5], 'metadata' => ['base_url' => 'ftp://x', 'client_id' => 5, 'namespace' => 5, 'timeout' => 301], 'automatic_dns' => 1, 'proxied_dns' => 1],
                ['name' => 'n', 'token' => 't', 'capabilities' => ['a' => 'dns', 'b' => 'secrets'], 'metadata' => ['base_url' => 'x', 'timeout' => 0], 'team_id' => 1],
            ] as $body) {
                $call('POST', $path, ['provider' => $provider, ...$body], 422);
            }
        }
        foreach (['cloudflare', 'hetzner', 'ocean', 'doppler', 'infisical', 'vault'] as $name) {
            $call('PATCH', "$path/store-$name", ['name' => ['x'], 'token' => 5, 'capabilities' => ['x', 'tunnel'], 'metadata' => 'x', 'automatic_dns' => 'x', 'proxied_dns' => 'x', 'provider' => 'vault'], 422);
            $call('PATCH', "$path/store-$name", ['name' => '', 'token' => null, 'capabilities' => [], 'metadata' => ['base_url' => 'ftp://x', 'client_id' => null, 'timeout' => 'x'], 'automatic_dns' => null, 'proxied_dns' => null], 422);
        }

        // Create
        $ok = ['body' => ['ok' => true]];
        $verify = ['match' => '/user/tokens/verify', 'body' => ['success' => true, 'result' => ['status' => 'active']]];
        $zones = fn (array ...$zones): array => ['success' => true, 'result' => $zones, 'result_info' => ['total_pages' => 1]];
        $zone = fn (string $id, string $name): array => ['id' => $id, 'name' => $name, 'account' => ['id' => 'account', 'name' => 'Acme']];
        $first = ['match' => 'zones?per_page=1', 'body' => $zones($zone('zone-a', 'A.example'))];
        $list = ['match' => 'zones?page=1', 'body' => $zones($zone('zone-a', 'A.example'), $zone('zone-b', 'b.example'))];
        $records = ['match' => '/dns_records', ...$ok];
        $dns = ['provider' => 'cloudflare', 'name' => 'CF', 'token' => ' cf-secret '];
        foreach ([
            [502, [['match' => 'verify', 'error' => 'connect']]], [502, [['match' => 'verify', 'error' => 'timeout']]], [400, [['match' => 'verify', 'status' => 401, 'body' => ['result' => ['status' => 'active']]]]],
            [400, [['match' => 'verify', 'body' => ['result' => ['status' => 'disabled']]]]], [400, [$verify, ['match' => 'zones?per_page=1', 'body' => $zones()]]], [400, [$verify, ['status' => 500] + $first]],
            [400, [$verify, $first, ['match' => '/dns_records', 'status' => 403]]], [400, [$verify, $first, $records, ['match' => 'zones?page=1', 'status' => 403]]], [502, [$verify, $first, $records, ['match' => 'zones?page=1', 'error' => 'connect']]],
        ] as [$status, $http]) {
            $call->outside(http: $http);
            $call('POST', $path, $dns, $status);
        }
        $call->outside(http: [$verify, $first, $records, $list, ['match' => '/cfd_tunnel', 'status' => 403]]);
        $call('POST', $path, $dns, 201, 'write');
        $call('POST', $path, [...$dns, 'capabilities' => ['dns', 'tunnel']], 400);
        $call->outside(http: [$verify, $first, $records, $list, ['match' => '/cfd_tunnel', ...$ok]]);
        $call('POST', $path, [...$dns, 'capabilities' => ['tunnel', 'dns', 'dns'], 'automatic_dns' => false, 'proxied_dns' => '1'], 201);
        $call->outside(http: [['match' => 'api.hetzner.cloud', 'body' => ['zones' => [['id' => 42, 'name' => 'Hetz.example']], 'meta' => ['pagination' => ['next_page' => null]]]], ['match' => 'api.digitalocean.com', 'body' => ['domains' => [['name' => 'ocean.example']]]]]);
        $call('POST', $path, ['provider' => 'hetzner', 'name' => 'H', 'token' => 'x', 'automatic_dns' => 0], 201);
        $call('POST', $path, ['provider' => 'digitalocean', 'name' => 'D', 'token' => 'x', 'automatic_dns' => true], 201);
        $call->outside(http: [['match' => 'https', 'status' => 401]]);
        foreach (['hetzner', 'digitalocean', 'doppler'] as $provider) {
            $call('POST', $path, [...$valid, 'provider' => $provider], 400);
        }
        $call->outside(http: [['match' => 'https', 'error' => 'connect']]);
        foreach (['hetzner' => 502, 'digitalocean' => 502, 'doppler' => 400] as $provider => $status) {
            $call('POST', $path, [...$valid, 'provider' => $provider], $status);
        }
        $infisical = ['provider' => 'infisical', 'name' => 'I', 'token' => 'client-secret', 'metadata' => ['base_url' => 'https://infisical.example.com/', 'client_id' => 'id', 'timeout' => '3', 'more' => 'x']];
        $vault = ['provider' => 'vault', 'name' => 'V', 'token' => 'vault-secret', 'capabilities' => ['secrets'], 'metadata' => ['base_url' => 'https://vault.example.com', 'namespace' => 'n', 'timeout' => null]];
        foreach ([$infisical, $vault] as $body) {
            $call->outside();
            $call('POST', $path, $body, 400);
            $call->outside(http: [['match' => 'https', 'error' => 'timeout']]);
            $call('POST', $path, $body, 400);
            foreach (['http://127.0.0.1:8200', 'https://localhost', 'https://missing.invalid', 'http://169.254.169.254'] as $url) {
                $call('POST', $path, array_replace_recursive($body, ['metadata' => ['base_url' => $url]]), 422);
            }
            $call->outside(http: [['match' => 'https', 'body' => ['accessToken' => 'x', 'data' => []]]]);
            $call('POST', $path, $body, 201);
            $call('POST', $path, array_replace_recursive($body, ['metadata' => ['namespace' => '', 'timeout' => 300]]), 201);
        }
        $call->outside(http: [['match' => 'login', 'body' => ['accessToken' => '']], ['match' => 'https', 'status' => 302, 'headers' => ['Location' => 'https://example.com/']]]);
        $call('POST', $path, $infisical, 400);
        $call('POST', $path, $vault, 400);
        $call->outside(http: [['match' => 'doppler', ...$ok]]);
        $call('POST', $path, [...$valid, 'metadata' => ['a' => 'b', 'empty' => '', 'none' => null, 'list' => [], 'no' => false]], 201);
        $call('POST', $path, [...$valid, 'token' => 'dp.sa.x', 'metadata' => ['x', null, 'y'], 'capabilities' => null], 201);

        // Update
        $call->outside();
        $call('PATCH', "$path/other-cloudflare", ['name' => 'x'], 404);
        $call('PATCH', "$path/store-doppler", [], 400);
        $call('PATCH', "$path/store-doppler", ['name' => 'Renamed'], 200, 'write');
        $call('PATCH', "$path/store-cloudflare", ['name' => 'Renamed']);
        $call('PATCH', "$path/store-cloudflare", ['name' => 'x', 'proxied_dns' => false], 400);
        $call('PATCH', "$path/store-doppler", ['token' => 'dp.st.new'], 400);
        $call('PATCH', "$path/store-infisical", ['metadata' => ['base_url' => 'https://other.example.com']], 422);
        $call('PATCH', "$path/store-vault", ['metadata' => ['namespace' => 'other'], 'token' => ' '], 422);
        $call('PATCH', "$path/store-vault", ['metadata' => ['base_url' => 'http://10.0.0.1/'], 'token' => 'new'], 422);
        $call('PATCH', "$path/store-infisical", ['metadata' => ['timeout' => '7']]);
        $call('PATCH', "$path/store-infisical", ['metadata' => ['timeout' => 8]], 400);
        $call->outside(http: [['match' => 'https', 'body' => ['accessToken' => 'x']]]);
        $call('PATCH', "$path/store-infisical", ['metadata' => ['timeout' => null, 'more' => 'x'], 'name' => 'I']);
        $call('PATCH', "$path/store-infisical", ['metadata' => ['client_id' => 'other'], 'token' => 'new-secret']);
        $call('PATCH', "$path/store-vault", ['metadata' => ['base_url' => 'https://vault.example.com/new', 'namespace' => ''], 'token' => 'new-secret']);
        $call('PATCH', "$path/store-doppler", ['token' => 'dp.sa.new', 'metadata' => ['x' => 1]]);
        ManagedDnsRecord::forceCreate(['uuid' => 'store-record', 'team_id' => $f->team->id, 'integration_token_id' => $f->cloudflare->id, 'dns_provider_zone_id' => $f->zones['used']->id, 'provider_record_id' => 'r', 'type' => 'A', 'name' => 'a.used.example', 'content' => '192.0.2.1', 'owned' => true]);
        $list = ['match' => 'zones?page=1', 'body' => $zones($zone('zone-kept', 'New.example'), $zone('zone-new', 'fresh.example'))];
        $call->outside(http: [$verify, $first, $records, ['match' => '/cfd_tunnel', ...$ok], ['match' => 'zones?page=1', 'status' => 500]]);
        $call('PATCH', "$path/store-cloudflare", ['capabilities' => ['dns', 'tunnel'], 'name' => 'Not saved'], 400);
        $call('PATCH', "$path/store-cloudflare", ['automatic_dns' => false]);
        $call->outside(http: [$verify, $first, $records, ['match' => '/cfd_tunnel', ...$ok], $list]);
        $call('PATCH', "$path/store-cloudflare", ['capabilities' => ['dns', 'tunnel'], 'automatic_dns' => '1', 'proxied_dns' => 0]);
        $call('PATCH', "$path/store-cloudflare", ['capabilities' => ['tunnel', 'dns'], 'token' => 'new']);

        // Zones
        $call('POST', "$path/other-cloudflare/sync-zones", null, 404);
        $call('POST', "$path/store-vault/sync-zones", null, 422);
        $call('POST', "$path/store-cloudflare/sync-zones");
        $call->outside(http: [['match' => 'zones?page=1', 'body' => $zones()]]);
        $call('POST', "$path/store-cloudflare/sync-zones", null, 200, 'write');
        $call->outside(http: [['match' => 'https', 'status' => 403]]);
        $call('POST', "$path/store-cloudflare/sync-zones", null, 400);
        $call('POST', "$path/store-hetzner/sync-zones", null, 400);
        $call->outside(http: [['match' => 'https', 'error' => 'connect']]);
        $call('POST', "$path/store-ocean/sync-zones", null, 502);

        // Delete
        foreach (['anonymous' => 401, 'write' => 403, 'read' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'foreign' => 404] as $role => $status) {
            $call('DELETE', "$path/store-doppler", null, $status, $role);
        }
        $call('DELETE', "$path/store-cloudflare", null, 409);
        DB::table('managed_dns_records')->delete();
        $call('DELETE', "$path/store-cloudflare");
        DB::table('secret_manager_links')->insert(['uuid' => 'store-link', 'resourceable_type' => $f->application->getMorphClass(), 'resourceable_id' => $f->application->id, 'integration_token_id' => $f->infisical->id, 'created_at' => now(), 'updated_at' => now()]);
        $call('DELETE', "$path/store-infisical", null, 409);
        $call('DELETE', "$path/store-doppler");
        $call('DELETE', "$path/store-doppler", null, 404);
    },
];
