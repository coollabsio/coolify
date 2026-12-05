<?php

use App\Actions\Proxy\GetProxyConfiguration;
use App\Actions\Proxy\GetTraefikCertificates;
use App\Actions\Proxy\SaveProxyConfiguration;
use App\Actions\Proxy\SaveTraefikAcmeFile;
use App\Jobs\RenewTraefikCertificatesJob;
use App\Jobs\RestartProxyJob;
use App\Livewire\Server\Proxy\Certificates;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use App\Services\TraefikAcmeService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Sleep;
use Livewire\Livewire;
use Symfony\Component\Yaml\Yaml;

uses(RefreshDatabase::class);

afterEach(fn () => Server::flushIdentityMap());

it('switches an existing Traefik configuration to P-384 certificates and keeps the other commands', function () {
    $configuration = withP384Certificates(Server::factory()->make(), <<<'YAML'
        services:
          traefik:
            command:
              - '--entrypoints.https.address=:443'
              - '--certificatesresolvers.letsencrypt.acme.keytype=RSA4096'
        YAML);

    expect(Yaml::parse($configuration)['services']['traefik']['command'])->toBe([
        '--entrypoints.https.address=:443',
        '--certificatesresolvers.letsencrypt.acme.keytype=EC384',
    ])->and(withP384Certificates(Server::factory()->make(), $configuration))->toBe($configuration);
});

it('renews certificates as P-384 and restores a certificate that Let\'s Encrypt does not issue', function () {
    Bus::fake();
    Sleep::fake();
    $acme = fn (array $certificates) => json_encode(['letsencrypt' => ['Certificates' => array_map(
        fn (string $name) => ['domain' => ['main' => explode(':', $name)[0]], 'certificate' => base64_encode($name), 'key' => ''],
        $certificates,
    )]]);
    $original = $acme(['renewed.example.com:rsa', 'limited.example.com:rsa']);
    GetTraefikCertificates::mock()->shouldReceive('contents')->andReturn($original, $acme(['renewed.example.com:p384']));
    GetProxyConfiguration::shouldRun()->andReturn("services:\n  traefik:\n    command: []\n");
    SaveProxyConfiguration::shouldRun()->once()->withArgs(fn (Server $server, string $configuration) => str_contains($configuration, 'acme.keytype=EC384'));
    $saved = [];
    SaveTraefikAcmeFile::mock()->shouldReceive('handle')->twice()->andReturnUsing(function (Server $server, string $contents) use (&$saved) {
        $saved[] = collect(app(TraefikAcmeService::class)->certificates($contents))->pluck('main_domain')->all();
    });
    $server = Server::factory()->create(['team_id' => Team::factory()->create()->id]);

    (new RenewTraefikCertificatesJob($server, collect(app(TraefikAcmeService::class)->certificates($original))->pluck('id')->all()))
        ->handle(app(GetTraefikCertificates::class), app(TraefikAcmeService::class));

    expect($saved)->toBe([[], ['renewed.example.com', 'limited.example.com']]);
    Bus::assertDispatchedSync(RestartProxyJob::class, 2);
});

it('lets only admins renew certificates as P-384', function (string $role, bool $renews) {
    Bus::fake();
    InstanceSettings::forceCreate(['id' => 0]);
    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user, ['role' => $role]);
    $this->actingAs($user);
    session(['currentTeam' => $team]);
    $server = Server::factory()->create(['team_id' => $team->id]);
    GetTraefikCertificates::shouldRun()->andReturn([
        ['id' => 'rsa', 'resolver' => 'letsencrypt', 'main_domain' => 'rsa.example.com', 'in_use' => true, 'key_type' => 'RSA 4096'],
        ['id' => 'p384', 'resolver' => 'letsencrypt', 'main_domain' => 'p384.example.com', 'in_use' => true, 'key_type' => 'ECDSA P-384'],
        ['id' => 'unused', 'resolver' => 'letsencrypt', 'main_domain' => 'old.example.com', 'in_use' => false, 'key_type' => 'RSA 4096'],
    ]);

    Livewire::test(Certificates::class, ['server' => $server])->call('renewAsP384');

    $renews
        ? Bus::assertDispatched(RenewTraefikCertificatesJob::class, fn (RenewTraefikCertificatesJob $job) => $job->certificateIds === ['rsa'])
        : Bus::assertNotDispatched(RenewTraefikCertificatesJob::class);
})->with([
    'admin' => ['admin', true],
    'member' => ['member', false],
]);
