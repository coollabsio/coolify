<?php

use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\Server;
use App\Models\ServiceApplication;
use Illuminate\Support\Str;

return static function (object $f, Closure $get): void {
    $token = static fn (object $owner, string $provider, string $name, ?array $metadata = null) => IntegrationToken::create([
        'team_id' => $owner->team->id, 'name' => $name, 'provider' => $provider,
        'capabilities' => ['dns'], 'metadata' => $metadata, 'token' => Str::random(),
    ]);
    $cloudflare = $token($f, 'cloudflare', 'Edge', ['automatic_dns' => false, 'proxied_dns' => true]);
    $hetzner = $token($f, 'hetzner', 'Second', ['proxied_dns' => true]);
    $vault = $token($f, 'vault', 'Vault');
    $foreign = $token($f->other, 'cloudflare', 'Foreign');
    $zone = static fn (IntegrationToken $owner, string $name, ?string $account = null) => $owner->dnsZones()->create([
        'provider_zone_id' => "$owner->id-$name", 'name' => $name, 'account_name' => $account,
    ]);
    $parent = $zone($cloudflare, 'example.test', 'Account');
    $child = $zone($cloudflare, 'shop.example.test');
    $zone($vault, 'ignored.test');
    $zone($foreign, 'store.example.test');

    $zones = '/api/v1/dns/zones';
    $get($zones, 401, 'anonymous');
    foreach (['deploy', 'write', 'member', 'project', 'application', 'server'] as $role) {
        $get($zones, 403, $role);
    }
    $get($zones, 200, 'foreign')->assertJsonCount(1);
    $get($zones, 200, 'instance')->assertJsonCount(0);

    $record = static fn (object $zone, string $name, array $extra = []) => $zone->managedRecords()->create($extra + [
        'team_id' => $zone->integrationToken->team_id, 'integration_token_id' => $zone->integration_token_id,
        'provider_record_id' => Str::random(), 'type' => 'A', 'name' => $name, 'content' => '8.8.4.4', 'owned' => true,
    ]);
    $record($child, 'cart.shop.example.test');
    $record($child, 'cart.shop.example.test', ['type' => 'AAAA', 'content' => '2606:4700::1', 'owned' => false]);
    $record($parent, 'unused.example.test');
    $get($zones, 200)->assertJsonCount(2)->assertJsonPath('0.managed_records_count', 1);
    $zone($hetzner, 'shop.example.test');

    $f->application->forceFill([
        'fqdn' => 'https://Cart.Shop.example.test.:8443/x, www.example.test ,http://,https://user:pw@cart.shop.example.test,https://[2001:db8::1]',
        'docker_compose_domains' => json_encode(['web' => ['domain' => 'https://api.example.test,http://outside.test'], 'empty' => ['domain' => null], 'odd' => 'text']),
    ])->saveQuietly();
    $f->service->applications()->delete();
    foreach (['http://10.example.test', 'https://9.example.test,https://10.example.test', null] as $i => $fqdn) {
        ServiceApplication::forceCreate(['uuid' => new_public_id(), 'name' => "part$i", 'service_id' => $f->service->id, 'fqdn' => $fqdn]);
    }
    foreach (['applications' => $f->application, 'services' => $f->service] as $family => $resource) {
        $path = "/api/v1/$family/{$resource->uuid}/dns";
        $get($path, 401, 'anonymous');
        $get($path, 403, 'deploy');
        $get($path, 404, 'server');
        $get($path, 404, 'foreign');
        $get("/api/v1/$family/missing/dns", 404);
        $get($path, 200, 'member');
        $get($path, 200, 'project');
        $get($path, $family === 'applications' ? 200 : 404, 'application');
    }
    $path = "/api/v1/applications/{$f->application->uuid}/dns";
    $get($path, 200)->assertJsonCount(5, 'hostnames')
        ->assertJsonPath('hostnames.2.hostname', 'cart.shop.example.test')
        ->assertJsonCount(2, 'hostnames.2.records')
        ->assertJsonCount(2, 'hostnames.2.providers')
        ->assertJsonMissingPath('hostnames.2.records.0.provider_record_id');

    // Address selection depends on the settings, the SSH address and the tunnel.
    $set = static function (Server $server, ?string $ip, ?string $v4, ?string $v6, bool $tunnel = false): void {
        Server::query()->whereKey($server->id)->toBase()->update(['ip' => $ip]);
        $server->settings()->update(['public_ipv4' => $v4, 'public_ipv6' => $v6, 'is_cloudflare_tunnel' => $tunnel]);
    };
    foreach ([
        ['8.8.8.8', null, null],
        ['8.8.8.8', '1.1.1.1', null],
        ['8.8.8.8', null, '2606:4700::2'],
        ['2606:4700::3', '10.0.0.5', null],
        ['192.168.1.2', null, null],
        ['100.64.3.4', null, null],
        ['224.0.0.1', null, null],
        ['fd00::1', '9.9.9.9', 'fe80::1'],
        ['::ffff:8.8.8.8', null, null],
        ['8.8.8.8', null, null, true],
        ['host.invalid', null, null],
        ['host.invalid', '1.1.1.1', null],
    ] as $case) {
        $set($f->server, ...$case);
        $get($path, 200);
        $get("/api/v1/services/{$f->service->uuid}/dns", 200);
    }

    // The Coolify host reads its public addresses from the instance settings.
    InstanceSettings::query()->whereKey(0)->update(['public_ipv4' => '9.9.9.10', 'public_ipv6' => '2606:4700::9']);
    $host = Server::forceCreate(['id' => 0, 'uuid' => new_public_id(), 'name' => 'host', 'ip' => 'host.docker.internal', 'private_key_id' => 1, 'team_id' => $f->team->id]);
    $f->service->forceFill(['server_id' => 0])->saveQuietly();
    try {
        $get("/api/v1/services/{$f->service->uuid}/dns", 200)->assertJsonPath('public_addresses', ['9.9.9.10', '2606:4700::9']);
    } finally {
        $f->service->forceFill(['server_id' => $f->server->id])->saveQuietly();
        $host->standaloneDockers()->delete();
        Server::query()->whereKey(0)->toBase()->delete();
    }
};
