<?php

use App\Enums\DomainDnsStatus;
use App\Livewire\Project\ClusterApplication\DomainDns;
use App\Models\DnsProviderZone;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\NodeWorkload;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;
use App\Services\Dns\DnsRecord;
use App\Services\Dns\DnsResolver;
use App\Services\Dns\DomainDnsStatusDetector;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Livewire\Livewire;

uses(RefreshDatabase::class);

/**
 * Answers NS queries from a map of name => name servers (false: the query fails) and records each query as
 * "<resolver> <name>".
 *
 * @param  array<string, list<string>|false>  $answers
 */
function fakeNameServers(array $answers): ArrayObject
{
    $queries = new ArrayObject;
    app()->bind(DnsResolver::class, fn ($app, array $parameters) => new class($parameters['server'], $answers, $queries) extends DnsResolver
    {
        public function __construct(private readonly string $resolver, private readonly array $answers, private readonly ArrayObject $queries)
        {
            parent::__construct($resolver);
        }

        public function query(string $host, string $type = DnsResolver::TYPE_A): array|false
        {
            $this->queries->append("{$this->resolver} {$host}");
            $answer = $this->answers[$host] ?? [];

            return $answer === false ? false : array_map(fn (string $name): DnsRecord => new DnsRecord($type, $name), $answer);
        }

        public function hasError(): bool
        {
            return false;
        }
    });

    return $queries;
}

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0, 'custom_dns_servers' => '192.0.2.53']);
    Cache::flush();
    $this->team = Team::factory()->create();
});

it('gives the DNS status of a domain for the team', function (array $tokens, array $answers, DomainDnsStatus $status, ?string $provider) {
    $otherTeam = Team::factory()->create();
    foreach ($tokens as $token) {
        $integrationToken = IntegrationToken::factory()->create([
            'team_id' => ($token['team'] ?? 'own') === 'own' ? $this->team->id : $otherTeam->id,
            'provider' => $token['provider'] ?? 'cloudflare',
            'metadata' => ['automatic_dns' => $token['automatic'] ?? true],
        ]);
        DnsProviderZone::factory()->for($integrationToken)->create(['name' => 'example.com']);
    }
    fakeNameServers($answers);

    expect(app(DomainDnsStatusDetector::class)->detect($this->team->id, 'app.example.com'))
        ->toBe(['status' => $status, 'provider' => $provider]);
})->with([
    'one zone with automatic DNS' => [[['automatic' => true]], [], DomainDnsStatus::Automatic, 'Cloudflare'],
    'one Hetzner zone with automatic DNS' => [[['provider' => 'hetzner']], [], DomainDnsStatus::Automatic, 'Hetzner DNS'],
    'one zone with automatic DNS off' => [[['automatic' => false]], [], DomainDnsStatus::AutomaticOff, 'Cloudflare'],
    'two zones of the team' => [[['provider' => 'cloudflare'], ['provider' => 'digitalocean']], [], DomainDnsStatus::AutomaticOff, null],
    'Cloudflare name servers, no token' => [[], ['example.com' => ['kim.ns.cloudflare.com', 'walt.ns.cloudflare.com']], DomainDnsStatus::NotConnected, 'Cloudflare'],
    'Hetzner DNS name servers, no token' => [[], ['example.com' => ['hydrogen.ns.hetzner.com', 'oxygen.ns.hetzner.com', 'helium.ns.hetzner.de']], DomainDnsStatus::NotConnected, 'Hetzner DNS'],
    'DigitalOcean name servers, no token' => [[], ['example.com' => ['ns1.digitalocean.com', 'ns2.digitalocean.com']], DomainDnsStatus::NotConnected, 'DigitalOcean DNS'],
    'a delegated subdomain at Cloudflare' => [[], ['app.example.com' => ['kim.ns.cloudflare.com'], 'example.com' => ['ns1.other-dns.net']], DomainDnsStatus::NotConnected, 'Cloudflare'],
    'only a zone of another team' => [[['team' => 'other']], ['example.com' => ['ns1.digitalocean.com']], DomainDnsStatus::NotConnected, 'DigitalOcean DNS'],
    'another DNS provider' => [[], ['example.com' => ['ns1.other-dns.net', 'ns2.other-dns.net']], DomainDnsStatus::Manual, null],
    'a look-alike name server' => [[], ['example.com' => ['ns1.digitalocean.com.evil.test']], DomainDnsStatus::Manual, null],
    'no NS records up to the registered domain' => [[], ['com' => ['a.gtld-servers.net']], DomainDnsStatus::Manual, null],
    'a failed NS query' => [[], ['app.example.com' => false, 'example.com' => ['kim.ns.cloudflare.com']], DomainDnsStatus::Manual, null],
]);

it('asks only the instance DNS servers, up to the registered domain, and keeps the answer for one hour', function () {
    InstanceSettings::query()->whereKey(0)->update(['custom_dns_servers' => '192.0.2.53, 198.51.100.53']);
    $queries = fakeNameServers(['shop.example.co.uk' => false]);
    $detector = app(DomainDnsStatusDetector::class);

    $detector->detect($this->team->id, 'api.shop.example.co.uk');
    $detector->detect($this->team->id, 'api.shop.example.co.uk');
    $detector->detect($this->team->id, 'www.example.co.uk');

    expect($queries->getArrayCopy())->toBe([
        '192.0.2.53 api.shop.example.co.uk',
        '192.0.2.53 shop.example.co.uk',
        '198.51.100.53 shop.example.co.uk',
        '192.0.2.53 www.example.co.uk',
        '192.0.2.53 example.co.uk',
    ]);

    $this->travel(61)->minutes();
    $detector->detect($this->team->id, 'api.shop.example.co.uk');
    expect($queries)->toHaveCount(8);
});

it('does not show the DNS status of a cluster application to a member of another team', function () {
    $owner = User::factory()->create();
    $team = $owner->teams()->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $workload = NodeWorkload::factory()->create([
        'team_id' => $team->id,
        'project_id' => $project->id,
        'environment_id' => Environment::factory()->create(['project_id' => $project->id])->id,
        'domains' => ['app.example.com'],
    ]);
    fakeNameServers(['example.com' => ['kim.ns.cloudflare.com']]);
    $stranger = User::factory()->create();

    Livewire::actingAs($stranger)->test(DomainDns::class, ['workload' => $workload])->assertForbidden();

    Livewire::actingAs($owner)->test(DomainDns::class, ['workload' => $workload])
        ->assertOk()
        ->assertSee('Cloudflare, not connected');
});
