<?php

use App\Jobs\ConfigureDnsRecordJob;
use App\Jobs\DeleteResourceJob;
use App\Jobs\ReleaseRemovedDnsHostnamesJob;
use App\Models\Application;
use App\Models\DnsProviderZone;
use App\Models\EnvironmentConfigLink;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use App\Models\Server;
use App\Models\Service;
use App\Models\User;
use App\Services\ProjectConfig\ConfigApplier;
use App\Services\ProjectConfig\ConfigRevisions;
use App\Services\ProjectConfig\ConfigTemplate;
use App\Services\ProjectConfig\HeldDeployments;
use App\Services\ProjectConfig\RepositoryFile;
use App\Services\ProjectConfig\RepositoryFileReader;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

/**
 * The applies run like a push webhook does: in a job, without a logged-in user.
 */
beforeEach(function () {
    Queue::fake([ConfigureDnsRecordJob::class, ReleaseRemovedDnsHostnamesJob::class, DeleteResourceJob::class]);
    $this->fx = projectConfigFixture();
    $this->fx['server']->update(['ip' => '203.0.113.10']);
    Server::flushIdentityMap();
    $this->link = EnvironmentConfigLink::factory()->create(['environment_id' => $this->fx['environment']->id])->fresh();
    $token = IntegrationToken::factory()->for($this->fx['team'])->create(['provider' => 'cloudflare', 'token' => 'cf-secret-value', 'capabilities' => ['dns']]);
    $this->zone = DnsProviderZone::factory()->for($token)->create(['provider_zone_id' => 'zone-1', 'name' => 'acme.com']);
    app()->instance(HeldDeployments::class, new class extends HeldDeployments
    {
        public function __construct() {}

        public function deploy(Application $application, ?string $commit): void {}

        public function restart(Model $resource, bool $created): void {}
    });
});

function dnsConfigApply(array $resources): void
{
    $file = json_encode(['version' => 1, 'resources' => $resources, 'environments' => ['production' => ['branch' => 'main']]]);
    $revision = app(ConfigRevisions::class)->record(test()->link, $file, 'api');
    app(ConfigApplier::class)->apply($revision);
    expect($revision->fresh()->status->value)->toBe('applied', (string) $revision->fresh()->error);
}

function dnsConfigApp(array $domains): array
{
    return [
        'type' => 'application',
        'server' => 'prod-1',
        'source' => ['repository' => 'https://github.com/acme/api', 'branch' => 'main'],
        'build' => ['pack' => 'dockerfile'],
        'ports' => ['exposes' => '3000'],
        'domains' => $domains,
    ];
}

function dnsConfigService(array $domains): array
{
    return [
        'type' => 'service',
        'server' => 'prod-1',
        'compose' => "services:\n  web:\n    image: 'nginx:alpine'\n    environment:\n      - SERVICE_URL_WEB_80\n",
        'services' => ['web' => ['domains' => $domains]],
    ];
}

/**
 * @return list<string>
 */
function queuedDnsHostnames(): array
{
    return Queue::pushed(ConfigureDnsRecordJob::class)->map(fn (ConfigureDnsRecordJob $job): string => $job->hostname)->sort()->values()->all();
}

it('queues an automatic dns record with team access for an application that coolify.json creates', function () {
    dnsConfigApply(['api' => dnsConfigApp(['https://api.acme.com'])]);

    $application = Application::query()->where('config_key', 'api')->sole();
    Queue::assertPushed(ConfigureDnsRecordJob::class, fn (ConfigureDnsRecordJob $job): bool => $job->hostname === 'api.acme.com'
        && $job->zoneId === $this->zone->id
        && $job->resourceId === $application->id
        && $job->content === '203.0.113.10'
        && $job->onlyUnusedHostname === false);
});

it('queues records only for added application domains and releases removed ones', function () {
    dnsConfigApply(['api' => dnsConfigApp(['https://api.acme.com', 'https://old.acme.com'])]);
    $application = Application::query()->where('config_key', 'api')->sole();
    ManagedDnsRecord::factory()->owned()->create(['dns_provider_zone_id' => $this->zone->id, 'name' => 'old.acme.com', 'content' => '203.0.113.10'])
        ->addReference($application);
    Queue::fake([ConfigureDnsRecordJob::class, ReleaseRemovedDnsHostnamesJob::class, DeleteResourceJob::class]);

    dnsConfigApply(['api' => dnsConfigApp(['https://api.acme.com', 'https://new.acme.com'])]);

    expect(queuedDnsHostnames())->toBe(['new.acme.com']);
    Queue::assertPushed(ReleaseRemovedDnsHostnamesJob::class, fn (ReleaseRemovedDnsHostnamesJob $job): bool => $job->resourceId === $application->id
        && $job->teamId === $this->fx['team']->id
        && $job->hostnames === ['old.acme.com']);
});

it('queues an automatic dns record for a compose service domain that coolify.json sets', function () {
    dnsConfigApply(['stack' => dnsConfigService(['https://stack.acme.com'])]);

    $web = Service::query()->where('config_key', 'stack')->sole()->applications()->where('name', 'web')->sole();
    Queue::assertPushed(ConfigureDnsRecordJob::class, fn (ConfigureDnsRecordJob $job): bool => $job->hostname === 'stack.acme.com'
        && $job->resourceType === $web->getMorphClass()
        && $job->resourceId === $web->id
        && $job->onlyUnusedHostname === false);
});

it('releases the record of a compose service domain that coolify.json renames', function () {
    dnsConfigApply(['stack' => dnsConfigService(['https://stack.acme.com'])]);
    $web = Service::query()->where('config_key', 'stack')->sole()->applications()->where('name', 'web')->sole();
    ManagedDnsRecord::factory()->owned()->create(['dns_provider_zone_id' => $this->zone->id, 'name' => 'stack.acme.com', 'content' => '203.0.113.10'])
        ->addReference($web);
    Queue::fake([ConfigureDnsRecordJob::class, ReleaseRemovedDnsHostnamesJob::class, DeleteResourceJob::class]);

    dnsConfigApply(['stack' => dnsConfigService(['https://web.acme.com'])]);

    expect(queuedDnsHostnames())->toBe(['web.acme.com']);
    Queue::assertPushed(ReleaseRemovedDnsHostnamesJob::class, fn (ReleaseRemovedDnsHostnamesJob $job): bool => $job->resourceType === $web->getMorphClass()
        && $job->resourceId === $web->id
        && $job->hostnames === ['stack.acme.com']);
});

it('uses the access of the user for automatic dns records of a template import', function (bool $teamAdmin, bool $onlyUnusedHostname) {
    $this->link->delete();
    // A member places resources only on a server where it can already write a resource.
    Application::factory()->create([
        'environment_id' => $this->fx['environment']->id,
        'destination_id' => $this->fx['destination']->id, 'destination_type' => $this->fx['destination']->getMorphClass(),
    ]);
    $user = User::factory()->create();
    $access = [['scope' => 'environment', 'uuid' => $this->fx['environment']->uuid, 'levels' => ['read', 'write', 'deploy']]];
    $this->fx['team']->members()->attach($user->id, $teamAdmin ? ['role' => 'admin'] : ['role' => 'member', 'access' => json_encode($access)]);
    $this->actingAs($user);
    $resources = ['api' => dnsConfigApp(['https://api.acme.com'])];
    unset($resources['api']['source']);
    app()->instance(RepositoryFileReader::class, new class($resources) extends RepositoryFileReader
    {
        public function __construct(private array $resources) {}

        public function read(EnvironmentConfigLink $link, ?string $commit = null): RepositoryFile
        {
            return new RepositoryFile(json_encode(['version' => 1, 'resources' => $this->resources]), str_repeat('b', 40), false);
        }
    });
    $link = EnvironmentConfigLink::factory()->make(['environment_id' => $this->fx['environment']->id, 'repository' => 'https://github.com/acme/api', 'branch' => 'main']);
    $link->setRelation('environment', $this->fx['environment']);

    app(ConfigTemplate::class)->create($link, $user->fresh(), null);

    Queue::assertPushed(ConfigureDnsRecordJob::class, fn (ConfigureDnsRecordJob $job): bool => $job->hostname === 'api.acme.com'
        && $job->onlyUnusedHostname === $onlyUnusedHostname);
})->with([
    'team admin' => [true, false],
    'member with a write grant on the environment only' => [false, true],
]);
