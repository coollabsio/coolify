<?php

use App\Enums\ProxyTypes;
use App\Livewire\Project\Application\PostQuantumReadiness;
use App\Livewire\Server\Proxy;
use App\Models\Application;
use App\Models\Environment;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Process;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Cache::put('coolify:versions', ['traefik' => ['v3.8' => '3.8.0']]);
    $this->team = Team::factory()->create();
    $user = User::factory()->create();
    $this->team->members()->attach($user, ['role' => 'owner']);
    $this->actingAs($user);
    session(['currentTeam' => $this->team]);
});

afterEach(fn () => Server::flushIdentityMap());

it('knows which Traefik versions have post-quantum TLS', function (?string $version, ?bool $expected) {
    expect(Server::traefikSupportsPostQuantumTls($version))->toBe($expected);
})->with([
    '2.11.25' => ['2.11.25', false],
    '2.11.26' => ['v2.11.26', true],
    '2.11 tag' => ['v2.11', true],
    '3.3.7' => ['v3.3.7', false],
    '3.4.1' => ['3.4.1', false],
    '3.4.3' => ['3.4.3', true],
    '3.5.0' => ['3.5.0', true],
    '3.10.0' => ['3.10.0', true],
    'latest' => ['latest', null],
]);

it('adds post-quantum TLS to the Traefik update callout only when the update adds it', function (string $version, bool $warns) {
    $server = Server::factory()->create([
        'team_id' => $this->team->id,
        'proxy' => ['type' => ProxyTypes::TRAEFIK->value, 'status' => 'running'],
        'detected_traefik_version' => $version,
    ]);

    Livewire::test(Proxy::class, ['server' => $server])
        ->{$warns ? 'assertSee' : 'assertDontSee'}('Post quantum ready:');
})->with([
    '3.3.7' => ['3.3.7', true],
    '3.8.0' => ['3.8.0', false],
]);

it('asks to update caddy-docker-proxy older than 2.10 for post-quantum TLS', function (string $image, bool $warns) {
    $server = Server::factory()->create([
        'team_id' => $this->team->id,
        'proxy' => [
            'type' => ProxyTypes::CADDY->value,
            'status' => 'running',
            'last_saved_proxy_configuration' => "services:\n  caddy:\n    image: '{$image}'\n",
        ],
    ]);

    Livewire::test(Proxy::class, ['server' => $server])
        ->{$warns ? 'assertSee' : 'assertDontSee'}('Post quantum ready:');
})->with([
    '2.9' => ['lucaslorentz/caddy-docker-proxy:2.9-alpine', true],
    '2.10' => ['lucaslorentz/caddy-docker-proxy:2.10-alpine', false],
    'custom image' => ['caddy:2.9', false],
]);

it('shows the key exchange and the certificate of each HTTPS domain of an application', function () {
    Process::fake(fn (PendingProcess $process) => Process::result(output: in_array('pq.example.com:443', $process->command, true)
        ? "   a:PKEY: EC, (secp384r1); sigalg: ecdsa-with-SHA384\nNegotiated TLS1.3 group: X25519MLKEM768\n"
        : "   a:PKEY: RSA, 4096 (bit); sigalg: sha256WithRSAEncryption\n   a:PKEY: RSA, 2048 (bit); sigalg: sha256WithRSAEncryption\nPeer Temp Key: X25519, 253 bits\n"));
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $application = Application::factory()->create([
        'environment_id' => Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $this->team->id])->id])->id,
        'destination_id' => StandaloneDocker::where('server_id', $server->id)->sole()->id,
        'destination_type' => StandaloneDocker::class,
        'fqdn' => 'https://pq.example.com,https://old.example.com:3000/api,http://plain.example.com',
    ]);

    Livewire::test(PostQuantumReadiness::class, ['application' => $application])
        ->call('checkDomains')
        ->assertSeeInOrder([
            'pq.example.com', 'Post quantum', 'X25519MLKEM768', 'Interim', 'ECDSA P-384',
            'old.example.com', 'Classical', 'X25519', 'Classical', 'RSA 2048',
            'plain.example.com', 'No HTTPS',
        ]);
});
