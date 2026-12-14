<?php

use App\Actions\Proxy\GetTraefikCertificates;
use App\Actions\Proxy\ListTraefikAcmeBackups;
use App\Actions\Proxy\SaveTraefikAcmeFile;
use App\Enums\ProxyTypes;
use App\Jobs\RenewTraefikCertificateJob;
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

uses(RefreshDatabase::class);

afterEach(fn () => Server::flushIdentityMap());

it('renews a certificate as P-384 and restores it when Let\'s Encrypt does not issue a new one', function (array $after, array $saved, int $restarts) {
    Bus::fake();
    Sleep::fake();
    $acme = fn (array $certificates) => json_encode(['letsencrypt' => ['Certificates' => array_map(
        fn (string $name) => ['domain' => ['main' => explode(':', $name)[0]], 'certificate' => base64_encode($name), 'key' => ''],
        $certificates,
    )]]);
    $original = $acme(['renewed.example.com:rsa', 'other.example.com:rsa']);
    GetTraefikCertificates::mock()->shouldReceive('contents')->andReturn($original, $acme($after));
    $savedDomains = [];
    SaveTraefikAcmeFile::mock()->shouldReceive('handle')->andReturnUsing(function (Server $server, string $contents) use (&$savedDomains) {
        $savedDomains[] = collect(app(TraefikAcmeService::class)->certificates($contents))->pluck('main_domain')->all();
    });
    $server = Server::factory()->create(['team_id' => Team::factory()->create()->id]);

    (new RenewTraefikCertificateJob($server, app(TraefikAcmeService::class)->certificates($original)[0]['id']))
        ->handle(app(GetTraefikCertificates::class), app(TraefikAcmeService::class));

    expect($savedDomains)->toBe($saved);
    Bus::assertDispatchedSync(RestartProxyJob::class, $restarts);
})->with([
    'renewed' => [['other.example.com:rsa', 'renewed.example.com:p384'], [['other.example.com']], 1],
    'rate limited' => [['other.example.com:rsa'], [['other.example.com'], ['other.example.com', 'renewed.example.com']], 2],
]);

it('restores the certificate when the renewal fails after the deletion', function () {
    Bus::fake();
    Sleep::fake();
    $original = json_encode(['letsencrypt' => ['Certificates' => [['domain' => ['main' => 'renewed.example.com'], 'certificate' => base64_encode('rsa'), 'key' => '']]]]);
    $calls = 0;
    GetTraefikCertificates::mock()->shouldReceive('contents')->andReturnUsing(function () use (&$calls, $original) {
        return match (++$calls) {
            1 => $original,
            2 => throw new RuntimeException('Connection lost'),
            default => json_encode(['letsencrypt' => ['Certificates' => []]]),
        };
    });
    $savedDomains = [];
    SaveTraefikAcmeFile::mock()->shouldReceive('handle')->andReturnUsing(function (Server $server, string $contents) use (&$savedDomains) {
        $savedDomains[] = collect(app(TraefikAcmeService::class)->certificates($contents))->pluck('main_domain')->all();
    });
    $server = Server::factory()->create(['team_id' => Team::factory()->create()->id]);

    expect(fn () => (new RenewTraefikCertificateJob($server, app(TraefikAcmeService::class)->certificates($original)[0]['id']))
        ->handle(app(GetTraefikCertificates::class), app(TraefikAcmeService::class)))->toThrow(RuntimeException::class);

    expect($savedDomains)->toBe([[], ['renewed.example.com']]);
    Bus::assertDispatchedSync(RestartProxyJob::class, 2);
});

it('lets admins renew a certificate as P-384 once the proxy configuration requests P-384', function (string $role, string $option, bool $renews) {
    Bus::fake();
    InstanceSettings::forceCreate(['id' => 0]);
    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user, ['role' => $role]);
    $this->actingAs($user);
    session(['currentTeam' => $team]);
    $server = Server::factory()->create([
        'team_id' => $team->id,
        'proxy' => ['type' => ProxyTypes::TRAEFIK->value, 'last_saved_proxy_configuration' => "command:\n  - '--certificatesresolvers.letsencrypt.acme.{$option}'\n"],
    ]);
    GetTraefikCertificates::shouldRun()->andReturn([
        ['id' => 'rsa', 'resolver' => 'letsencrypt', 'main_domain' => 'rsa.example.com', 'sans' => [], 'store' => null, 'expires_at' => null, 'in_use' => true, 'key_type' => 'RSA 4096'],
    ]);

    ListTraefikAcmeBackups::shouldRun()->andReturn([]);

    Livewire::test(Certificates::class, ['server' => $server])
        ->call('loadTraefikCertificates')
        ->{$renews ? 'assertSee' : 'assertDontSee'}('Renew as P-384')
        ->call('renewAsP384', 'rsa');

    $renews
        ? Bus::assertDispatched(RenewTraefikCertificateJob::class, fn (RenewTraefikCertificateJob $job) => $job->certificateId === 'rsa')
        : Bus::assertNotDispatched(RenewTraefikCertificateJob::class);
})->with([
    'admin' => ['admin', 'keytype=EC384', true],
    'member' => ['member', 'keytype=EC384', false],
    'admin before the reset' => ['admin', 'httpchallenge=true', false],
]);
