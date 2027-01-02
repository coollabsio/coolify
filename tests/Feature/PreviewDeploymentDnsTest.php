<?php

use App\Enums\ApplicationDeploymentStatus;
use App\Events\DnsRecordConfigurationFinished;
use App\Jobs\ApplicationDeploymentJob;
use App\Jobs\ConfigureDnsRecordJob;
use App\Jobs\ReleaseManagedDnsRecordsJob;
use App\Jobs\ReleaseRemovedDnsHostnamesJob;
use App\Livewire\Project\Application\PreviewDomains;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\DnsProviderZone;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use App\Services\Dns\DnsRecordManager;
use App\Services\Dns\ManagedDnsHostnameLock;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\Client\Events\ResponseReceived;
use Illuminate\Http\Client\Request;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Sleep;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    // Only the DNS jobs run, on the sync queue.
    Queue::fake()->except([ConfigureDnsRecordJob::class, ReleaseManagedDnsRecordsJob::class, ReleaseRemovedDnsHostnamesJob::class]);
    Notification::fake();
    Sleep::fake();
    config(['constants.ssh.mux_enabled' => false, 'app.maintenance.store' => 'array']);
    InstanceSettings::forceCreate(['id' => 0]);

    $this->team = Team::factory()->create();
    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
        'ip' => '203.0.113.10',
    ]);
    $this->server->settings->forceFill([
        'is_reachable' => true,
        'is_usable' => true,
        'ssh_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl',
    ])->saveQuietly();
    $this->application = previewDnsApplication($this->team, $this->server, 'https://app.example.com');
    $this->preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 7,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify-examples/pull/7',
        'docker_registry_image_tag' => 'pr-7',
    ]);

    $this->token = IntegrationToken::factory()->for($this->team)->create([
        'provider' => 'cloudflare', 'token' => 'secret', 'metadata' => ['automatic_dns' => true],
    ]);
    DnsProviderZone::factory()->for($this->token)->create(['provider_zone_id' => 'zone-1', 'name' => 'example.com']);

    fakeRemoteProcesses(['*' => fn (PendingProcess $process) => Process::result(output: match (true) {
        str_contains(remoteProcessScript($process), 'docker version --format') => '27.0.1',
        str_contains(remoteProcessScript($process), 'echo $HOME') => '/root',
        default => '',
    })]);

    // The A records in the Cloudflare zone, keyed by record ID.
    $this->records = [];
    Http::fake(function (Request $request) {
        expect($request->url())->toStartWith('https://api.cloudflare.com/client/v4/zones/zone-1/dns_records');
        $id = str(parse_url($request->url(), PHP_URL_PATH))->after('dns_records')->ltrim('/')->value();
        if ($request->method() === 'POST') {
            $id = 'record-'.(count($this->records) + 1);
            $this->records[$id] = ['id' => $id, ...$request->data()];
        } elseif ($request->method() === 'PATCH') {
            $this->records[$id] = [...$this->records[$id], ...$request->data()];
        } elseif ($request->method() === 'DELETE') {
            unset($this->records[$id]);
        }
        if ($id !== '') {
            return Http::response(['success' => true, 'result' => $this->records[$id] ?? ['id' => $id]]);
        }

        return Http::response(['success' => true, 'result' => array_values(array_filter(
            $this->records,
            fn (array $record): bool => $record['name'] === $request->data()['name'],
        ))]);
    });
});

afterEach(fn () => Server::flushIdentityMap());

function previewDnsApplication(Team $team, Server $server, string $domain): Application
{
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();

    return Application::factory()->create([
        'environment_id' => Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $team->id])->id])->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockerimage',
        'docker_registry_image_name' => 'nginx',
        'docker_registry_image_tag' => 'alpine',
        'ports_exposes' => '80',
        'fqdn' => $domain,
        'preview_url_template' => '{{pr_id}}.{{domain}}',
    ]);
}

function deployPreviewForDns(Application $application): ApplicationDeploymentQueue
{
    $deployment = ApplicationDeploymentQueue::create([
        'application_id' => $application->id,
        'deployment_uuid' => new_public_id(),
        'server_id' => $application->destination->server_id,
        'destination_id' => $application->destination_id,
        'commit' => 'HEAD',
        'pull_request_id' => 7,
        'status' => ApplicationDeploymentStatus::IN_PROGRESS->value,
    ]);
    $job = new ApplicationDeploymentJob($deployment->id);
    try {
        $job->handle();
    } catch (Throwable $e) {
        $job->failed($e);
    }

    return $deployment->refresh();
}

test('a preview deployment creates the dns record of its domain, and deleting the preview removes it', function () {
    $deployment = deployPreviewForDns($this->application);

    expect($deployment->status)->toBe('finished')
        ->and($deployment->logs)->toContain('Adding DNS record for 7.app.example.com.')
        ->and($this->records)->toHaveCount(1)
        ->and($this->records['record-1'])->toMatchArray(['type' => 'A', 'name' => '7.app.example.com', 'content' => '203.0.113.10']);

    $this->preview->delete();

    expect($this->records)->toBe([]);
});

test('a redeploy of a preview asks cloudflare again only when the server address changed', function () {
    deployPreviewForDns($this->application);
    $requests = count(Http::recorded());

    deployPreviewForDns($this->application);
    expect(count(Http::recorded()))->toBe($requests);

    $this->server->update(['ip' => '203.0.113.20']);
    Server::flushIdentityMap();
    deployPreviewForDns($this->application->fresh());

    expect($this->records)->toHaveCount(1)
        ->and($this->records['record-1']['content'])->toBe('203.0.113.20');
});

test('a preview deployment changes no dns record without automatic dns', function () {
    $this->token->update(['metadata' => ['automatic_dns' => false]]);

    expect(deployPreviewForDns($this->application)->status)->toBe('finished')
        ->and($this->records)->toBe([]);
});

test('a preview deployment does not claim a hostname that another application uses', function () {
    previewDnsApplication($this->team, $this->server, 'https://7.app.example.com');

    expect(deployPreviewForDns($this->application)->status)->toBe('finished')
        ->and($this->records)->toBe([]);
});

test('a preview that is deleted before its queued dns job runs gets no record', function () {
    $zone = DnsProviderZone::sole();
    $this->preview->delete();

    (new ConfigureDnsRecordJob(
        $this->team->id, $zone->id, $this->preview->getMorphClass(), $this->preview->id, '7.app.example.com', '203.0.113.10',
    ))->handle(app(DnsRecordManager::class));

    expect($this->records)->toBe([]);
});

test('a preview domain that is replaced before its queued dns job runs gets no record', function () {
    $this->preview->update(['fqdn' => 'https://custom.example.com']);

    (new ConfigureDnsRecordJob(
        $this->team->id, DnsProviderZone::sole()->id, $this->preview->getMorphClass(), $this->preview->id, '7.app.example.com', '203.0.113.10',
    ))->handle(app(DnsRecordManager::class));

    expect($this->records)->toBe([])
        ->and(ManagedDnsRecord::count())->toBe(0);
});

test('a preview domain that is replaced while its dns record is created keeps no record', function () {
    Event::fake([DnsRecordConfigurationFinished::class]);
    $this->preview->update(['fqdn' => 'https://7.app.example.com']);
    $created = [];
    Event::listen(function (ResponseReceived $event) use (&$created): void {
        if ($event->request->method() === 'POST') {
            $created[] = $event->request->data()['name'];
            $this->preview->update(['fqdn' => 'https://custom.example.com']);
        }
    });

    (new ConfigureDnsRecordJob(
        $this->team->id, DnsProviderZone::sole()->id, $this->preview->getMorphClass(), $this->preview->id, '7.app.example.com', '203.0.113.10',
    ))->handle(app(DnsRecordManager::class));

    expect($created)->toBe(['7.app.example.com'])
        ->and($this->records)->toBe([])
        ->and(ManagedDnsRecord::count())->toBe(0);
    Event::assertNotDispatched(DnsRecordConfigurationFinished::class);
});

test('a delayed dns job does not point the preview back at the old server address', function () {
    $staleJob = new ConfigureDnsRecordJob(
        $this->team->id, DnsProviderZone::sole()->id, $this->preview->getMorphClass(), $this->preview->id, '7.app.example.com', '203.0.113.10',
    );
    $this->server->update(['ip' => '203.0.113.20']);
    deployPreviewForDns($this->application->fresh());
    $statuses = $this->preview->fresh()->domain_dns_statuses;

    $staleJob->handle(app(DnsRecordManager::class));

    expect($this->records)->toHaveCount(1)
        ->and($this->records['record-1']['content'])->toBe('203.0.113.20')
        ->and($this->preview->fresh()->domain_dns_statuses)->toBe($statuses);
});

test('a dns job writes nothing when the server address changes while it waits for the hostname', function (bool $recordExists) {
    $this->preview->update(['fqdn' => 'https://7.app.example.com']);
    if ($recordExists) {
        deployPreviewForDns($this->application);
        $this->records['record-1']['content'] = '203.0.113.30';
    }
    $recordsBefore = $this->records;
    $changesAfterLocks = $recordExists ? 1 : 0;
    app()->instance(ManagedDnsHostnameLock::class, new class($this->server, $changesAfterLocks) extends ManagedDnsHostnameLock
    {
        public function __construct(private Server $server, private int $locksBeforeChange)
        {
            parent::__construct();
        }

        public function run(int $teamId, string $hostname, callable $callback): mixed
        {
            if ($this->locksBeforeChange-- === 0) {
                $this->server->update(['ip' => '203.0.113.20']);
            }

            return parent::run($teamId, $hostname, $callback);
        }
    });
    app()->forgetInstance(DnsRecordManager::class);

    (new ConfigureDnsRecordJob(
        $this->team->id, DnsProviderZone::sole()->id, $this->preview->getMorphClass(), $this->preview->id, '7.app.example.com', '203.0.113.10',
    ))->handle(app(DnsRecordManager::class));

    expect($this->server->fresh()->ip)->toBe('203.0.113.20')
        ->and($this->records)->toBe($recordsBefore);
})->with([
    'before the create' => [false],
    'between the conflict and the replacement' => [true],
]);

test('generating a new preview domain removes the dns record of the replaced domain', function () {
    $user = User::factory()->create();
    $this->team->members()->attach($user->id, ['role' => 'owner']);
    $this->actingAs($user);
    session(['currentTeam' => $this->team]);
    $this->preview->update(['fqdn' => 'https://custom.example.com']);
    deployPreviewForDns($this->application);
    expect(array_column($this->records, 'name'))->toBe(['custom.example.com']);

    Livewire::test(PreviewDomains::class, ['preview' => $this->preview->fresh()])->call('generateDomain');

    expect($this->preview->fresh()->fqdn)->toBe('https://7.app.example.com')
        ->and($this->records)->toBe([]);
});

test('the preview page of the new interface shows the dns result of its own preview only', function () {
    $user = User::factory()->create();
    $this->team->members()->attach($user->id, ['role' => 'owner']);
    $this->actingAs($user);
    session(['currentTeam' => $this->team]);
    $url = route('project.application.preview-deployments.domains', [
        'project_uuid' => $this->application->environment->project->uuid,
        'environment_uuid' => $this->application->environment->uuid,
        'application_uuid' => $this->application->uuid,
    ]);
    $send = fn (int $previewId) => $this->postJson($url, [
        'previewId' => $this->preview->id,
        'action' => 'dnsFinished',
        'event' => (new DnsRecordConfigurationFinished(
            $this->team->id, $this->preview->getMorphClass(), $previewId, '7.app.example.com', false, 'Cloudflare', 'The zone is <b>locked</b>.',
        ))->broadcastWith(),
    ])->assertOk();

    expect($send($this->preview->id)->json('toasts.0.description'))
        ->toBe('DNS record could not be added for 7.app.example.com: The zone is &lt;b&gt;locked&lt;/b&gt;.');
    expect($send($this->preview->id + 1)->json())->toBe([]);
});
