<?php

use App\Enums\ProxyTypes;
use App\Livewire\Server\Proxy;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Storage;
use Livewire\Livewire;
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

it('asks to change a proxy configuration that does not request P-384 certificates', function (ProxyTypes $type, string $configuration, ?bool $requestsP384) {
    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user, ['role' => 'owner']);
    $this->actingAs($user);
    session(['currentTeam' => $team]);
    $server = Server::factory()->create([
        'team_id' => $team->id,
        'proxy' => ['type' => $type->value, 'status' => 'running', 'last_saved_proxy_configuration' => $configuration],
    ]);

    expect($server->proxyRequestsP384Certificates())->toBe($requestsP384);
    Livewire::test(Proxy::class, ['server' => $server])
        ->{$requestsP384 === false ? 'assertSee' : 'assertDontSee'}('Request P-384 certificates');
})->with([
    'Traefik' => [ProxyTypes::TRAEFIK, "services:\n  traefik:\n    command:\n      - '--certificatesresolvers.letsencrypt.acme.httpchallenge=true'\n", false],
    'Traefik with P-384' => [ProxyTypes::TRAEFIK, "services:\n  traefik:\n    command:\n      - '--certificatesresolvers.letsencrypt.acme.keytype=EC384'\n", true],
    'Traefik with its own key type' => [ProxyTypes::TRAEFIK, "services:\n  traefik:\n    command:\n      - '--certificatesresolvers.letsencrypt.acme.keytype=RSA4096'\n", null],
    'Traefik without Let\'s Encrypt' => [ProxyTypes::TRAEFIK, "services:\n  traefik:\n    command: []\n", null],
    'Caddy' => [ProxyTypes::CADDY, "services:\n  caddy:\n    labels:\n      - coolify.managed=true\n", false],
    'Caddy with P-384' => [ProxyTypes::CADDY, "services:\n  caddy:\n    labels:\n      - caddy.key_type=p384\n", true],
]);
