<?php

use App\Enums\ProxyTypes;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Storage;
use Symfony\Component\Yaml\Yaml;

uses(RefreshDatabase::class);

afterEach(fn () => Server::flushIdentityMap());

it('requests the P-384 certificates that Let\'s Encrypt recommends in the default proxy configuration', function (ProxyTypes $type, string $service, string $option, string $expected) {
    InstanceSettings::forceCreate(['id' => 0]);
    Storage::fake('ssh-keys');
    Process::fake();
    config(['constants.ssh.mux_enabled' => false]);
    $team = Team::factory()->create();
    $server = Server::factory()->create([
        'team_id' => $team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id,
    ]);
    $server->proxy->set('type', $type->value);
    $server->save();

    $configuration = Yaml::parse(generateDefaultProxyConfiguration($server->fresh()));

    expect($configuration['services'][$service][$option])->toContain($expected);
})->with([
    'Traefik' => [ProxyTypes::TRAEFIK, 'traefik', 'command', '--certificatesresolvers.letsencrypt.acme.keytype=EC384'],
    'Caddy' => [ProxyTypes::CADDY, 'caddy', 'labels', 'caddy.key_type=p384'],
]);

it('adds the P-384 key type to an existing proxy configuration when the proxy starts', function (ProxyTypes $type, string $configuration, ?string $expected) {
    $server = Server::factory()->make();
    $server->proxy->set('type', $type->value);

    $started = addP384CertificateKeyType($server, $configuration);

    $expected === null ? expect($started)->toBe($configuration) : expect($started)->toContain($expected);
})->with([
    'Traefik' => [ProxyTypes::TRAEFIK, "services:\n  traefik:\n    image: 'traefik:v3.8'\n    command:\n      - '--certificatesresolvers.letsencrypt.acme.httpchallenge=true'\n", "- '--certificatesresolvers.letsencrypt.acme.httpchallenge=true'\n      - '--certificatesresolvers.letsencrypt.acme.keytype=EC384'"],
    'Caddy' => [ProxyTypes::CADDY, "services:\n  caddy:\n    image: 'lucaslorentz/caddy-docker-proxy:2.13-alpine'\n    labels:\n      - coolify.managed=true\n", '- caddy.key_type=p384'],
    'Traefik without Let\'s Encrypt' => [ProxyTypes::TRAEFIK, "services:\n  traefik:\n    image: 'traefik:v3.8'\n", null],
    'Traefik with its own key type' => [ProxyTypes::TRAEFIK, "services:\n  traefik:\n    image: 'traefik:v3.8'\n    command:\n      - '--certificatesresolvers.letsencrypt.acme.keytype=RSA4096'\n", null],
]);
