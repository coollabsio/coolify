<?php

use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\DnsProviderZone;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use App\Models\ServiceApplication;
use App\Services\Dns\ManagedDnsHostnameLock;
use Illuminate\Support\Facades\Cache;
use Tests\Support\LaravelGoWrites\Support\Calls;

$comment = fn (string $uuid): string => "managed-by: coolify default/$uuid";
$cloudflare = 'https://api.cloudflare.com/client/v4/zones/cf-zone/dns_records';
$hetzner = 'https://api.hetzner.cloud/v1/zones/42/rrsets';
$ocean = 'https://api.digitalocean.com/v2/domains/ocean.example/records';

$record = function (string $uuid, string $name, object $zone, string $id, array $users, bool $owned = true, string $content = '203.0.113.10', string $type = 'A'): ManagedDnsRecord {
    $managed = ManagedDnsRecord::forceCreate(['uuid' => $uuid, 'team_id' => $zone->integrationToken->team_id, 'integration_token_id' => $zone->integration_token_id, 'dns_provider_zone_id' => $zone->id, 'provider_record_id' => $id, 'type' => $type, 'name' => $name, 'content' => $content, 'owned' => $owned]);
    foreach ($users as $user) {
        $managed->addReference($user);
    }

    return $managed;
};

return [
    'fixtures' => function (object $f): void {
        foreach ([$f, $f->other] as $side) {
            $side->server->settings->forceFill(['public_ipv4' => $side === $f ? '203.0.113.10' : '203.0.113.20', 'public_ipv6' => $side === $f ? '2001:db8:5::10' : null])->saveQuietly();
            foreach (['cloudflare' => ['cf-zone', 'example.com'], 'hetzner' => ['42', 'hetz.example'], 'digitalocean' => ['ocean.example', 'ocean.example']] as $provider => [$zone, $name]) {
                $token = IntegrationToken::forceCreate(['uuid' => "$side->name-$provider", 'team_id' => $side->team->id, 'provider' => $provider, 'name' => ucfirst($provider), 'token' => "$side->name-secret", 'capabilities' => ['dns']]);
                $side->{$provider} = DnsProviderZone::forceCreate(['uuid' => "$side->name-$provider-zone", 'integration_token_id' => $token->id, 'provider_zone_id' => $zone, 'name' => $name]);
            }
        }
        // A second token for the same zone, so that the caller has to choose one.
        $second = IntegrationToken::forceCreate(['uuid' => 'store-second', 'team_id' => $f->team->id, 'provider' => 'cloudflare', 'name' => 'Second', 'token' => 'second-secret', 'capabilities' => ['dns'], 'metadata' => ['proxied_dns' => true]]);
        DnsProviderZone::forceCreate(['uuid' => 'store-twice-zone', 'integration_token_id' => $f->cloudflare->integration_token_id, 'provider_zone_id' => 'cf-twice', 'name' => 'twice.example']);
        DnsProviderZone::forceCreate(['uuid' => 'store-second-zone', 'integration_token_id' => $second->id, 'provider_zone_id' => 'cf-twice', 'name' => 'twice.example']);

        $names = ['app.example.com', 'www.example.com', 'shared.example.com', 'app.hetz.example', 'hetz.example', 'app.ocean.example', 'ocean.example', 'app.twice.example', 'app.unknown.example'];
        $f->application->forceFill(['fqdn' => implode(',', array_map(fn (string $name): string => "https://$name", $names)), 'domain_dns_statuses' => null])->saveQuietly();
        $f->service->applications()->delete();
        ServiceApplication::forceCreate(['uuid' => 'store-web', 'name' => 'web', 'service_id' => $f->service->id, 'fqdn' => 'https://svc.example.com:8080/path,https://shared.example.com']);
        ServiceApplication::forceCreate(['uuid' => 'store-api', 'name' => 'api', 'service_id' => $f->service->id, 'fqdn' => 'https://api.example.com,https://svc.example.com']);
        ServiceApplication::forceCreate(['uuid' => 'other-web', 'name' => 'web', 'service_id' => $f->other->service->id, 'fqdn' => 'https://www.example.com']);
        ApplicationPreview::forceCreate(['uuid' => 'store-preview', 'application_id' => $f->application->id, 'pull_request_id' => 7, 'pull_request_html_url' => 'https://git.example.com/7', 'fqdn' => 'https://pr-7.example.com']);
        $f->compose = Application::factory()->create($f->location + ['uuid' => 'store-compose', 'name' => 'compose', 'build_pack' => 'dockercompose', 'fqdn' => null]);
        $f->compose->forceFill(['docker_compose_domains' => json_encode(['web' => ['domain' => 'https://compose.example.com,http://second.example.com'], 'db' => ['domain' => '']])])->saveQuietly();
        $f->labels = Application::factory()->create($f->location + ['uuid' => 'store-labels', 'name' => 'labels', 'fqdn' => null, 'custom_labels' => base64_encode("traefik.http.routers.x.rule=Host(`label.example.com`)\ncaddy_0=https://caddy.example.com")]);
        $f->labels->settings()->update(['is_container_label_readonly_enabled' => false]);
        $f->labels->forceFill(['custom_labels' => base64_encode("traefik.http.routers.x.rule=Host(`label.example.com`)\ncaddy_0=https://caddy.example.com")])->saveQuietly();
    },

    'run' => function (object $f, Calls $call) use ($record, $comment, $cloudflare, $hetzner, $ocean): void {
        // PHP measures the wait for a busy hostname with the clock that Calls fixes.
        app()->bind(ManagedDnsHostnameLock::class, fn () => new ManagedDnsHostnameLock(waitSeconds: 0));
        $app = '/api/v1/applications/store-application/dns';
        $service = '/api/v1/services/store-service/dns';
        $found = fn (array ...$records): array => ['match' => "GET $cloudflare?", 'body' => ['success' => true, 'result' => $records]];
        $remote = fn (string $id, string $name, string $content, ?string $comment = null, string $type = 'A'): array => compact('id', 'type', 'name', 'content', 'comment') + ['proxied' => false, 'ttl' => 1];
        $created = ['match' => "POST $cloudflare", 'body' => ['success' => true, 'result' => ['id' => 'cf-new']]];
        // The provider gives each new record another ID.
        $create = function (string $path, array $body, int $status = 201, string $role = 'root') use ($call, $created, $found): void {
            static $id = 0;
            $id++;
            $call->outside(http: [$found(), ['body' => ['success' => true, 'result' => ['id' => "cf-new-$id"]]] + $created]);
            $call('POST', $path, $body, $status, $role);
        };

        // Access
        $bodies = [['POST', '', ['hostname' => 'app.example.com']], ['POST', '/replace', ['hostname' => 'app.example.com', 'record_id' => 'a', 'current' => 'b']], ['DELETE', '/app.example.com', null]];
        foreach ([$app, $service] as $base) {
            foreach ($bodies as [$method, $path, $body]) {
                foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
                    $call($method, $base.$path, $body, $status, $role);
                }
                $call($method, str_replace('store-', 'missing-', $base).$path, $body, 404);
            }
        }

        // Validation
        foreach (['', '/replace'] as $path) {
            foreach ([['x' => 1], ['hostname' => 5, 'address' => [], 'integration_token_uuid' => 1, 'record_id' => 1, 'current' => []], ['hostname' => str_repeat('a', 256), 'record_id' => ' ', 'current' => null], ['hostname' => null, 'team_id' => 0]] as $body) {
                $call('POST', $app.$path, $body, 422);
                $call('POST', $service.$path, $body, 422);
            }
            foreach (['{"hostname":', null, '[]'] as $body) {
                $call('POST', $app.$path, $body, 400);
            }
        }
        $call('POST', "$app?hostname=app.example.com", ['address' => '203.0.113.10'], 422);

        // Choice of the hostname, the token and the address
        foreach ([
            ['hostname' => 'foreign.example.com'],
            ['hostname' => 'pr-7.example.com'],
            ['hostname' => 'app.unknown.example'],
            ['hostname' => 'app.twice.example'],
            ['hostname' => 'app.example.com', 'integration_token_uuid' => 'store-hetzner'],
            ['hostname' => 'app.example.com', 'integration_token_uuid' => 'other-cloudflare'],
            ['hostname' => 'app.example.com', 'address' => '10.0.0.1'],
            ['hostname' => 'app.example.com', 'address' => '203.0.113.99'],
            ['hostname' => 'app.example.com', 'address' => 'nonsense'],
        ] as $body) {
            $call('POST', $app, $body, 422);
            $call('POST', "$app/replace", $body + ['record_id' => 'a', 'current' => 'b'], 422);
        }

        // Create
        $create($app, ['hostname' => ' App.Example.COM. '], 201, 'write');
        $create($app, ['hostname' => 'app.example.com', 'address' => '2001:DB8:5:0::10'], 201);
        $create($service, ['hostname' => 'api.example.com'], 201, 'scoped');
        $create($service, ['hostname' => 'svc.example.com', 'integration_token_uuid' => 'store-cloudflare'], 201, 'granted');
        $create('/api/v1/applications/store-compose/dns', ['hostname' => 'second.example.com'], 201);
        $create('/api/v1/applications/store-labels/dns', ['hostname' => 'label.example.com'], 422);
        $twice = str_replace('cf-zone', 'cf-twice', $cloudflare);
        $call->outside(http: [['match' => "GET $twice?", 'body' => ['success' => true, 'result' => []]], ['match' => "POST $twice", 'body' => ['success' => true, 'result' => ['id' => 'cf-2']]]]);
        $call('POST', $app, ['hostname' => 'app.twice.example', 'integration_token_uuid' => 'store-second'], 201);

        // Another resource uses the hostname
        foreach (['scoped' => 403, 'granted' => 403, 'scopedResource' => 403, 'write' => 201] as $role => $status) {
            $create($app, ['hostname' => 'shared.example.com'], $status, $role);
            $create($app, ['hostname' => 'www.example.com'], $status, $role);
        }

        // Adopt, conflict and several records
        $call->outside(http: [$found($remote('cf-1', 'www.example.com', '203.0.113.10', 'by hand'))]);
        $call('POST', $app, ['hostname' => 'www.example.com'], 201);
        $call->outside(http: [$found($remote('cf-9', 'www.example.com', '198.51.100.7', 'by hand'))]);
        $call('POST', $app, ['hostname' => 'www.example.com'], 409);
        $call->outside(http: [$found($remote('cf-9', 'www.example.com', '198.51.100.7'), $remote('cf-10', 'www.example.com', '198.51.100.8'))]);
        $call('POST', $app, ['hostname' => 'www.example.com'], 400);
        $call('POST', "$app/replace", ['hostname' => 'www.example.com', 'record_id' => 'cf-9', 'current' => '198.51.100.7'], 400);

        // Replace
        $patched = ['match' => "PATCH $cloudflare/cf-9", 'body' => ['success' => true, 'result' => ['id' => 'cf-9']]];
        $call->outside(http: [$found($remote('cf-9', 'www.example.com', '198.51.100.7', 'by hand')), $patched]);
        $replace = ['hostname' => 'www.example.com', 'record_id' => 'cf-9', 'current' => '198.51.100.7'];
        $call('POST', "$app/replace", ['record_id' => 'cf-8'] + $replace, 400);
        $call('POST', "$app/replace", ['current' => '198.51.100.8'] + $replace, 400);
        $call('POST', "$app/replace", $replace, 403, 'scoped');
        $call('POST', "$app/replace", $replace, 403, 'granted');
        $call('POST', "$app/replace", $replace);
        $call('POST', "$app/replace", ['address' => '2001:db8:5::10', 'integration_token_uuid' => 'store-cloudflare'] + $replace);
        // A record that Coolify created, and that no other resource uses, needs no access on the whole team.
        $record('managed-own', 'app.example.com', $f->cloudflare, 'cf-own', [$f->application], content: '198.51.100.7');
        $call->outside(http: [
            $found($remote('cf-own', 'app.example.com', '198.51.100.7', $comment('managed-own'))),
            ['match' => "PATCH $cloudflare/cf-own", 'body' => ['success' => true, 'result' => ['id' => 'cf-own']]],
        ]);
        $call('POST', "$app/replace", ['hostname' => 'app.example.com', 'record_id' => 'cf-own', 'current' => '198.51.100.7'], 200, 'scoped');

        // Errors of the provider
        foreach ([['status' => 403], ['status' => 500], ['error' => 'connect'], ['error' => 'timeout'], ['status' => 200, 'body' => 'no json']] as $reply) {
            $status = isset($reply['error']) ? 500 : 400;
            if (! isset($reply['error']) && ! isset($reply['body'])) {
                $call->outside(http: [['match' => "GET $cloudflare", ...$reply]]);
                $call('POST', $app, ['hostname' => 'app.example.com'], $status);
            }
            if (! isset($reply['error'])) {
                $call->outside(http: [$found(), ['match' => "POST $cloudflare", ...$reply]]);
                $call('POST', $app, ['hostname' => 'app.example.com'], $status);
            }
        }

        // Hetzner
        $done = ['action' => ['id' => 7, 'status' => 'success', 'error' => null]];
        $sets = fn (array ...$sets): array => ['match' => "GET $hetzner?", 'body' => ['rrsets' => $sets]];
        ManagedDnsRecord::query()->delete();
        $call->outside(http: [$sets(), ['match' => "POST $hetzner", 'status' => 201, 'body' => $done]]);
        $call('POST', $app, ['hostname' => 'app.hetz.example'], 201);
        $call('POST', $app, ['hostname' => 'hetz.example', 'address' => '2001:db8:5::10'], 201);
        $running = ['action' => ['id' => 7, 'status' => 'running']];
        ManagedDnsRecord::query()->delete();
        $call->outside(http: [$sets(), ['match' => "POST $hetzner", 'status' => 201, 'body' => $running], ['match' => 'GET https://api.hetzner.cloud/v1/zones/actions/7', 'sequence' => [['body' => $running], ['body' => $done]]]]);
        $call('POST', $app, ['hostname' => 'app.hetz.example'], 201);
        foreach ([['status' => 'error', 'error' => ['message' => 'locked']], ['status' => 'error'], ['status' => 'odd']] as $action) {
            ManagedDnsRecord::query()->delete();
            $call->outside(http: [$sets(), ['match' => "POST $hetzner", 'status' => 201, 'body' => ['action' => ['id' => 7] + $action]]]);
            $call('POST', $app, ['hostname' => 'app.hetz.example'], 400);
        }
        foreach ([401, 403, 422, 429] as $status) {
            ManagedDnsRecord::query()->delete();
            $call->outside(http: [['match' => $hetzner, 'status' => $status, 'body' => ['error' => ['code' => $status === 422 ? 'incorrect_zone_mode' : 'x']]]]);
            $call('POST', $app, ['hostname' => 'app.hetz.example'], 400);
        }
        $set = ['name' => 'app', 'type' => 'A', 'ttl' => 60, 'records' => [['value' => '198.51.100.7', 'comment' => 'by hand']]];
        ManagedDnsRecord::query()->delete();
        $call->outside(http: [$sets($set), ['match' => "POST $hetzner/app/A/actions/set_records", 'status' => 201, 'body' => $done]]);
        $call('POST', $app, ['hostname' => 'app.hetz.example'], 409);
        $call('POST', "$app/replace", ['hostname' => 'app.hetz.example', 'record_id' => 'app/A/198.51.100.7', 'current' => '198.51.100.7']);

        // DigitalOcean keeps the ownership in a TXT record next to the record.
        $records = fn (string $query, array ...$records): array => ['match' => "GET $ocean?name=$query", 'body' => ['domain_records' => $records]];
        ManagedDnsRecord::query()->delete();
        $call->outside(http: [['match' => "GET $ocean?", 'body' => ['domain_records' => []]], ['match' => "POST $ocean", 'sequence' => [['status' => 201, 'body' => ['domain_record' => ['id' => 100]]], ['status' => 201, 'body' => ['domain_record' => ['id' => 101]]]]]]);
        $call('POST', $app, ['hostname' => 'app.ocean.example'], 201);
        ManagedDnsRecord::query()->delete();
        $call('POST', $app, ['hostname' => 'ocean.example', 'address' => '2001:db8:5::10'], 201);
        ManagedDnsRecord::query()->delete();
        $call->outside(http: [['match' => "GET $ocean?", 'body' => ['domain_records' => []]], ['match' => "POST $ocean", 'sequence' => [['status' => 201, 'body' => ['domain_record' => ['id' => 100]]], ['status' => 500]]], ['match' => "DELETE $ocean/100", 'status' => 204]]);
        $call('POST', $app, ['hostname' => 'app.ocean.example'], 400);
        ManagedDnsRecord::query()->delete();
        $call->outside(http: [['match' => "GET $ocean?", 'body' => ['domain_records' => []]], ['match' => "POST $ocean", 'sequence' => [['status' => 201, 'body' => ['domain_record' => ['id' => 100]]], ['status' => 500]]], ['match' => "DELETE $ocean/100", 'status' => 500]]);
        $call('POST', $app, ['hostname' => 'app.ocean.example'], 400);
        ManagedDnsRecord::query()->delete();
        $call->outside(http: [$records('app.ocean.example', ['id' => 5, 'type' => 'A', 'name' => 'app', 'data' => '198.51.100.7', 'ttl' => 90]), ['match' => "GET $ocean?", 'body' => ['domain_records' => []]], ['match' => "PATCH $ocean/5", 'body' => ['domain_record' => ['id' => 5]]]]);
        $call('POST', $app, ['hostname' => 'app.ocean.example'], 409);
        $call('POST', "$app/replace", ['hostname' => 'app.ocean.example', 'record_id' => '5', 'current' => '198.51.100.7']);
        foreach ([401, 403, 429, 500] as $status) {
            ManagedDnsRecord::query()->delete();
            $call->outside(http: [['match' => $ocean, 'status' => $status]]);
            $call('POST', $app, ['hostname' => 'app.ocean.example'], 400);
        }

        // Another change holds the hostname.
        $lock = Cache::lock(ManagedDnsHostnameLock::key($f->team->id, 'app.example.com'), 60);
        expect($lock->get())->toBeTrue();
        $call->outside(http: [$found(), $created]);
        $call('POST', $app, ['hostname' => 'app.example.com'], 423);
        $call('POST', "$app/replace", ['hostname' => 'app.example.com', 'record_id' => 'a', 'current' => 'b'], 423);
        $lock->forceRelease();

        // Release
        $call->outside();
        $call('DELETE', "$app/nothing.example.com", null, 404);
        ManagedDnsRecord::query()->delete();
        $delete = ['match' => "DELETE $cloudflare/", 'body' => ['success' => true, 'result' => ['id' => 'x']]];
        $release = function (string $case, array $http, int $status, string $role = 'root', array $users = [], bool $owned = true, string $query = '', string $name = 'old.example.com') use ($f, $call, $app, $record): void {
            $record("managed-$case", $name, $f->cloudflare, "cf-$case", [$f->application, ...$users], $owned);
            $call->outside(http: $http);
            $call('DELETE', "$app/$name$query", null, $status, $role);
            ManagedDnsRecord::query()->delete();
        };
        $one = fn (string $case, string $content = '203.0.113.10', ?string $mark = null): array => ['match' => "GET $cloudflare/cf-$case", 'body' => ['success' => true, 'result' => $remote("cf-$case", 'old.example.com', $content, $mark ?? $comment("managed-$case"))]];
        $release('deleted', [$one('deleted'), $delete], 200);
        $release('scoped', [$one('scoped'), $delete], 200, 'scoped');
        $release('gone', [['match' => 'GET', 'status' => 404]], 200);
        $release('gone2', [$one('gone2'), ['match' => 'DELETE', 'status' => 404]], 200);
        $release('changed', [$one('changed', '198.51.100.7')], 200);
        $release('marked', [$one('marked', mark: 'by hand')], 200);
        $release('foreign', [], 200, owned: false);
        $release('keep', [], 200, query: '?delete_record=false');
        $release('keep2', [], 200, query: '?delete_record=0');
        $release('odd', [$one('odd'), $delete], 200, query: '?delete_record=x');
        $release('shared', [], 200, users: [$f->compose]);
        $release('label', [], 200, name: 'label.example.com');
        $release('caddy', [], 200, name: 'caddy.example.com');
        $release('preview', [], 200, name: 'pr-7.example.com');
        $release('used', [], 422, name: 'app.example.com');
        $release('error', [['match' => 'GET', 'status' => 500]], 502);
        $release('timeout', [['match' => 'GET', 'error' => 'timeout']], 502);
        $record('managed-svc', 'old.example.com', $f->cloudflare, 'cf-svc', [ServiceApplication::query()->where('uuid', 'store-api')->sole()]);
        $call->outside(http: [$one('svc'), $delete]);
        $call('DELETE', "$service/OLD.example.com", null, 200, 'granted');

        $record('managed-busy', 'old.example.com', $f->cloudflare, 'cf-busy', [$f->application]);
        $lock = Cache::lock(ManagedDnsHostnameLock::key($f->team->id, 'old.example.com'), 60);
        expect($lock->get())->toBeTrue();
        $call('DELETE', "$app/old.example.com", null, 423);
        $lock->forceRelease();

        // Another Coolify instance manages a transferred server.
        $f->server->forceFill(['server_metadata' => ['transfer' => ['status' => 'transferred']]])->saveQuietly();
        $call->outside(http: [$found(), $created]);
        $call('POST', $app, ['hostname' => 'app.example.com'], 400);
        $call('POST', $service, ['hostname' => 'api.example.com'], 400);
        $call('DELETE', "$app/old.example.com", null, 200);
    },
];
