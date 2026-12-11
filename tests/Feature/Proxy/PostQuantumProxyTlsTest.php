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
use Illuminate\Testing\TestResponse;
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

it('shows the key exchange, certificates, and TLS of the proxy and of Cloudflare in front of it', function () {
    Process::fake(function (PendingProcess $process) {
        [$target, $domain, $extra] = [$process->command[3], $process->command[5], array_slice($process->command, 6)];
        $cloudflare = $target === 'cf.example.com:443';
        if ($extra !== []) {
            return Process::result(output: $cloudflare ? "New, TLSv1.0, Cipher is AES128-SHA\nProtocol: TLSv1\n" : '');
        }
        if ($target === '192.0.2.10:443' && $domain === 'direct.example.com') {
            return Process::result(exitCode: 1);
        }
        $curve = $cloudflare ? 'prime256v1' : 'secp384r1';

        return Process::result(
            output: "   a:PKEY: EC, ({$curve}); sigalg: x\n   a:PKEY: EC, ({$curve}); sigalg: x\nNegotiated TLS1.3 group: X25519MLKEM768\n-----BEGIN CERTIFICATE-----\n{$curve}\n-----END CERTIFICATE-----\n",
            errorOutput: 'Connecting to '.($cloudflare ? '104.16.0.1' : '192.0.2.10')."\n",
        );
    });
    $server = Server::factory()->create(['team_id' => $this->team->id, 'ip' => '192.0.2.10']);
    $application = Application::factory()->create([
        'environment_id' => Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $this->team->id])->id])->id,
        'destination_id' => StandaloneDocker::where('server_id', $server->id)->sole()->id,
        'destination_type' => StandaloneDocker::class,
        'fqdn' => 'https://cf.example.com,https://direct.example.com,http://plain.example.com',
    ]);

    $html = Livewire::test(PostQuantumReadiness::class, ['application' => $application])->call('checkDomains')->html();

    TestResponse::fromBaseResponse(response($html))->assertSeeInOrder([
        'cf.example.com',
        'Visitors → Cloudflare', 'X25519MLKEM768', 'ECDSA P-256', 'CA ECDSA P-256', 'Outdated', 'TLS 1.0 accepted, no forward secrecy',
        'Cloudflare → Proxy', 'X25519MLKEM768', 'ECDSA P-384', 'CA ECDSA P-384', 'Modern', 'TLS 1.2+',
        'direct.example.com', 'Visitors → Proxy', 'X25519MLKEM768',
        'plain.example.com', 'No HTTPS',
        'Cloudflare: under SSL/TLS > Edge Certificates, set Minimum TLS Version to TLS 1.2 and choose the Modern or Compatible cipher suites.',
    ]);
});
