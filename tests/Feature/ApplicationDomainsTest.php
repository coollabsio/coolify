<?php

use App\Jobs\CheckDomainDnsJob;
use App\Jobs\ConfigureDnsRecordJob;
use App\Jobs\ServerFilesFromServerJob;
use App\Livewire\Project\Application\Domains;
use App\Livewire\Project\Application\General;
use App\Livewire\Project\Application\PreviewDomains;
use App\Livewire\Project\Application\Previews;
use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\DnsProviderZone;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use App\Services\Dns\ManagedDnsRecordCleanup;
use App\Support\DnsRecordHints;
use App\Support\ValidationPatterns;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Blade;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Str;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->withoutVite();
    config(['app.maintenance.driver' => 'file']);

    InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(
        ['id' => 0],
        [
            'id' => 0,
            'is_dns_validation_enabled' => false,
        ]
    ));

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);

    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);

    $keyId = DB::table('private_keys')->insertGetId([
        'uuid' => (string) Str::uuid(),
        'name' => 'Test Key',
        'private_key' => 'test-key',
        'team_id' => $this->team->id,
        'created_at' => now(),
        'updated_at' => now(),
    ]);

    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => $keyId,
        'ip' => '203.0.113.10',
    ]);

    $this->server->settings()->update([
        'is_reachable' => true,
        'is_usable' => true,
    ]);

    StandaloneDocker::withoutEvents(function () {
        $this->destination = StandaloneDocker::firstOrCreate(
            ['server_id' => $this->server->id, 'network' => 'coolify'],
            ['uuid' => (string) Str::uuid(), 'name' => 'test-docker']
        );
    });

    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);

    $this->application = Application::factory()->create([
        'uuid' => (string) Str::uuid(),
        'name' => 'Domains App',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'fqdn' => null,
        'redirect' => 'both',
        'build_pack' => 'nixpacks',
    ]);

    $this->application->settings()->update([
        'is_container_label_readonly_enabled' => true,
    ]);
});

it('uses safe domain validation rules on the domains form', function () {
    $component = new Domains;
    $method = new ReflectionMethod($component, 'rules');
    $rules = $method->invoke($component);

    $validator = validator([
        'newDomain' => 'http://$(whoami).example.com',
    ], [
        'newDomain' => $rules['newDomain'],
    ]);

    expect($validator->fails())->toBeTrue()
        ->and($validator->errors()->has('newDomain'))->toBeTrue();
});

it('does not add a single-label hostname as an application domain', function () {
    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomainParts.host', 'aaa')
        ->call('addDomain')
        ->assertDispatched('error');

    expect($this->application->fresh()->fqdn)->toBeNull();
});

it('keeps a compose domain removed when the service declares a magic URL variable', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => <<<'YAML'
services:
  web:
    image: nginx:alpine
    environment:
      SERVICE_URL_WEB: /api
YAML,
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://web.example.com/api'],
        ]),
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);
    $domainKey = hash('sha256', 'https://web.example.com/api|web');

    $component
        ->call('removeDomainByKey', $domainKey)
        ->assertDispatched('success')
        ->assertSet('domainRows', []);

    expect(json_decode($this->application->fresh()->docker_compose_domains, true))
        ->toMatchArray(['web' => ['domain' => null]]);
});

it('generates a preview domain when the application has no domain', function () {
    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 41,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/41',
    ]);

    Livewire::test(PreviewDomains::class, ['preview' => $preview])
        ->call('generateDomain')
        ->assertDispatched('success');

    expect($preview->fresh()->fqdn)
        ->not->toBeNull()
        ->toContain('41.');
});

it('generates compose preview domains when the application has no domains', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n",
        'docker_compose_domains' => null,
    ]);

    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 42,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/42',
    ]);

    Livewire::test(PreviewDomains::class, ['preview' => $preview])
        ->call('generateDomain')
        ->assertDispatched('success');

    expect($preview->fresh()->fqdn)
        ->not->toBeNull()
        ->toContain('42.');
});

it('derives preview domain services from compose and defaults the selected service', function () {
    Queue::fake();

    $this->application->update([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n  worker-pr-49:\n    image: nginx:alpine\n  database:\n    image: postgres:17\n",
        'docker_compose_domains' => null,
    ]);

    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 49,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/49',
        'docker_compose_domains' => json_encode([
            'removed-service' => ['domain' => ''],
        ]),
    ]);

    Livewire::test(PreviewDomains::class, ['preview' => $preview])
        ->assertViewHas('composeServices', ['web', 'worker-pr-49'])
        ->assertSet('newDomainService', 'web')
        ->set('newDomainService', 'worker-pr-49')
        ->set('newDomainParts.host', 'worker-preview.example.com')
        ->call('addDomain')
        ->assertHasNoErrors()
        ->assertSet('newDomainService', 'web');

    $preview->generate_preview_fqdn_compose();

    expect(json_decode($preview->fresh()->docker_compose_domains, true))
        ->toHaveKey('worker-pr-49')
        ->not->toHaveKey('worker');
});

it('handles compose parsing failures without exposing stale preview services', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services: [\n",
        'docker_compose_domains' => null,
    ]);

    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 52,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/52',
        'docker_compose_domains' => json_encode([
            'stale-service' => ['domain' => ''],
        ]),
    ]);

    Livewire::test(PreviewDomains::class, ['preview' => $preview])
        ->assertViewHas('composeServices', [])
        ->assertSet('newDomainService', null);
});

it('does not erase preview domains when compose parsing fails during persistence', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n  worker:\n    image: nginx:alpine\n",
    ]);

    $storedDomains = [
        'web' => ['domain' => 'https://web-preview.example.com'],
        'worker' => ['domain' => 'https://worker-preview.example.com'],
    ];
    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 53,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/53',
        'docker_compose_domains' => json_encode($storedDomains),
        'fqdn' => 'https://web-preview.example.com,https://worker-preview.example.com',
    ]);

    $component = Livewire::test(PreviewDomains::class, ['preview' => $preview]);

    $application = Mockery::mock($component->instance()->preview->application)->makePartial();
    $application->shouldReceive('parse')->once()->andThrow(new RuntimeException('Temporary parse failure'));
    $component->instance()->preview->setRelation('application', $application);

    $component->instance()->removeDomain(0);

    expect(json_decode($preview->fresh()->docker_compose_domains, true))->toBe($storedDomains)
        ->and($preview->fresh()->fqdn)->toBe('https://web-preview.example.com,https://worker-preview.example.com')
        ->and($component->get('domainRows'))->toHaveCount(2);
});

it('preserves empty compose service slots after removing the last preview domain', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n  worker:\n    image: nginx:alpine\n",
        'docker_compose_domains' => null,
    ]);

    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 50,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/50',
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://web-preview.example.com'],
        ]),
        'fqdn' => 'https://web-preview.example.com',
    ]);

    Livewire::test(PreviewDomains::class, ['preview' => $preview])
        ->call('removeDomain', 0)
        ->assertViewHas('composeServices', ['web', 'worker']);

    expect(json_decode($preview->fresh()->docker_compose_domains, true))->toBe([
        'web' => ['domain' => ''],
        'worker' => ['domain' => ''],
    ]);
});

it('rejects missing and unknown services when adding compose preview domains', function (?string $service) {
    Queue::fake();

    $this->application->update([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n",
        'docker_compose_domains' => null,
    ]);

    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 51,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/51',
    ]);

    Livewire::test(PreviewDomains::class, ['preview' => $preview])
        ->set('newDomainParts.host', 'preview.example.com')
        ->set('newDomainService', $service)
        ->call('addDomain')
        ->assertHasErrors('newDomainService')
        ->assertCount('domainRows', 0);

    expect($preview->fresh()->docker_compose_domains)->toBeNull()
        ->and($preview->fresh()->fqdn)->toBeNull();
    Queue::assertNothingPushed();
})->with([null, 'unknown']);

it('generates a compose preview domain only for the selected service', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n  api:\n    image: nginx:alpine\n",
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://web.example.com'],
            'api' => ['domain' => 'https://api.example.com'],
        ]),
    ]);

    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 48,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/48',
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://custom-web.example.net'],
            'api' => ['domain' => 'https://custom-api.example.net'],
        ]),
        'fqdn' => 'https://custom-web.example.net,https://custom-api.example.net',
    ]);

    Livewire::test(PreviewDomains::class, ['preview' => $preview])
        ->set('newDomainService', 'api')
        ->call('generateDomain')
        ->assertDispatched('success');

    $domains = json_decode($preview->fresh()->docker_compose_domains, true);

    expect($domains['web']['domain'])->toBe('https://custom-web.example.net')
        ->and($domains['api']['domain'])->toStartWith('https://custom-api.example.net,')
        ->and($domains['api']['domain'])->toContain('48.api.example.com');
});

it('keeps compose services without application domains private when configuring a preview', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n  worker:\n    image: nginx:alpine\n",
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://web.example.com'],
            'worker' => ['domain' => ''],
        ]),
    ]);

    Livewire::test(Previews::class, ['application' => $this->application->fresh()])
        ->set('parameters', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'application_uuid' => $this->application->uuid,
        ])
        ->call('add', 43, 'https://github.com/coollabsio/coolify/pull/43');

    $preview = ApplicationPreview::query()
        ->where('application_id', $this->application->id)
        ->where('pull_request_id', 43)
        ->firstOrFail();
    $composeDomains = json_decode($preview->docker_compose_domains, true);

    expect($composeDomains['web']['domain'])
        ->toContain('web.example.com')
        ->and($composeDomains['worker']['domain'])->toBe('')
        ->and($preview->fqdn)->toContain('web.example.com')
        ->not->toContain('worker');
});

it('generates a domain when configuring a preview', function () {
    Livewire::test(Previews::class, ['application' => $this->application->fresh()])
        ->set('parameters', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'application_uuid' => $this->application->uuid,
        ])
        ->call('add', 43, 'https://github.com/coollabsio/coolify/pull/43')
        ->assertDispatched('success');

    $preview = ApplicationPreview::query()
        ->where('application_id', $this->application->id)
        ->where('pull_request_id', 43)
        ->firstOrFail();

    expect($preview->fqdn)
        ->not->toBeNull()
        ->toContain('43.');
});

it('manages preview domains and their dns status', function () {
    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 44,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/44',
        'fqdn' => 'https://44.example.com',
    ]);

    Livewire::test(PreviewDomains::class, ['preview' => $preview])
        ->assertSet('domainRows.0.url', 'https://44.example.com')
        ->call('checkDomainDns', 0)
        ->assertSet('domainRows.0.dns_status', 'checking')
        ->call('pollDnsChecks')
        ->assertSet('domainRows.0.dns_status', 'skipped')
        ->set('newDomainParts.host', 'second.example.com')
        ->call('addDomain')
        ->assertHasNoErrors()
        ->assertDispatched('success')
        ->assertCount('domainRows', 2)
        ->call('removeDomain', 0)
        ->assertCount('domainRows', 1);

    expect($preview->fresh()->fqdn)->toBe('https://second.example.com')
        ->and($preview->fresh()->domain_dns_statuses)->not->toBeNull();
});

it('removes the intended preview domains by stable identities after reindexing', function () {
    $domains = [
        'https://first.example.com',
        'https://second.example.com',
        'https://third.example.com',
    ];
    $domainKeys = array_map(fn (string $domain): string => hash('sha256', $domain.'|'), $domains);
    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 47,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/47',
        'fqdn' => implode(',', $domains),
    ]);

    Livewire::test(PreviewDomains::class, ['preview' => $preview])
        ->call('removeDomainByKey', $domainKeys[0])
        ->assertSet('domainRows.0.url', $domains[1])
        ->call('removeDomainByKey', $domainKeys[1])
        ->assertCount('domainRows', 1)
        ->assertSet('domainRows.0.url', $domains[2]);

    expect($preview->fresh()->fqdn)->toBe($domains[2]);
});

it('renders preview domain delete confirmations with stable keys', function () {
    $domains = [
        'https://first.example.com',
        'https://second.example.com',
    ];
    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 48,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/48',
        'fqdn' => implode(',', $domains),
    ]);

    $renderedHtml = html_entity_decode(
        Livewire::test(PreviewDomains::class, ['preview' => $preview])->html(),
        ENT_QUOTES,
    );

    foreach ($domains as $domain) {
        $domainKey = hash('sha256', $domain.'|');

        expect($renderedHtml)->toMatch("/submitAction:\\s*[\"']removeDomainByKey\\({$domainKey}\\)[\"']/");
    }

    expect($renderedHtml)->not->toMatch('/submitAction:\\s*[\"\']removeDomain\\(\\d+\\)[\"\']/');
});

it('removes only the matching compose preview domain when services share a URL', function () {
    $url = 'https://shared.example.com';
    $this->application->update([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n  worker:\n    image: nginx:alpine\n",
    ]);
    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 49,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/49',
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => $url],
            'worker' => ['domain' => $url],
        ]),
    ]);

    Livewire::test(PreviewDomains::class, ['preview' => $preview])
        ->call('removeDomainByKey', hash('sha256', $url.'|worker'))
        ->assertCount('domainRows', 1)
        ->assertSet('domainRows.0.url', $url)
        ->assertSet('domainRows.0.service', 'web');

    expect(json_decode($preview->fresh()->docker_compose_domains, true))->toBe([
        'web' => ['domain' => $url],
        'worker' => ['domain' => ''],
    ]);
});

it('adds a preview domain and starts its dns check asynchronously', function () {
    Queue::fake();

    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 45,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/45',
    ]);

    Livewire::test(PreviewDomains::class, ['preview' => $preview])
        ->set('newDomainParts.host', 'preview.example.com')
        ->call('addDomain')
        ->assertCount('domainRows', 1)
        ->assertSet('domainRows.0.dns_status', 'checking')
        ->assertDispatched('success', 'Domain added. DNS check started.');

    Queue::assertPushed(CheckDomainDnsJob::class, fn (CheckDomainDnsJob $job): bool => $job->resource->is($preview)
        && $job->url === 'https://preview.example.com');

    expect($preview->fresh()->fqdn)->toBe('https://preview.example.com')
        ->and(collect($preview->fresh()->domain_dns_statuses)->first()['status'])->toBe('checking');
});

it('notifies when an asynchronous preview dns check finds a mismatch', function () {
    $url = 'https://preview.example.com';
    $statusKey = hash('sha256', $url.'|');
    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 46,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/46',
        'fqdn' => $url,
        'domain_dns_statuses' => [
            $statusKey => [
                'status' => 'checking',
                'message' => 'Checking DNS...',
                'check_id' => 'preview-check',
            ],
        ],
    ]);

    $component = Livewire::test(PreviewDomains::class, ['preview' => $preview])
        ->assertSet('domainRows.0.dns_status', 'checking');

    $preview->update([
        'domain_dns_statuses' => [
            $statusKey => [
                'status' => 'failed',
                'message' => 'Required DNS record type A pointing to 203.0.113.10',
                'expected_ip' => '203.0.113.10',
                'checked_at' => now()->toIso8601String(),
            ],
        ],
    ]);

    $component->call('pollDnsChecks')
        ->assertSet('domainRows.0.dns_status', 'failed')
        ->assertDispatched('error', 'DNS is not configured for preview.example.com. Review the required DNS record. If you changed it recently, DNS propagation can take some time, so please try again later.');
});

it('does not overwrite a completed preview dns result with stale checking state', function () {
    $url = 'https://preview.example.com';
    $statusKey = hash('sha256', $url.'|');
    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 48,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/48',
        'fqdn' => $url,
        'domain_dns_statuses' => [
            $statusKey => [
                'status' => 'checking',
                'message' => 'Checking DNS...',
                'check_id' => 'stale-check',
            ],
        ],
    ]);

    $component = Livewire::test(PreviewDomains::class, ['preview' => $preview]);

    $preview->update([
        'domain_dns_statuses' => [
            $statusKey => [
                'status' => 'ok',
                'message' => 'DNS looks correct.',
                'check_id' => 'completed-check',
            ],
        ],
    ]);

    $method = new ReflectionMethod($component->instance(), 'persistDnsStatuses');
    $method->invoke($component->instance());

    expect($preview->fresh()->domain_dns_statuses[$statusKey])
        ->toMatchArray([
            'status' => 'ok',
            'message' => 'DNS looks correct.',
            'check_id' => 'completed-check',
        ]);
});

it('links the labels warning to the container labels section', function () {
    $this->application->settings()->update(['is_container_label_readonly_enabled' => false]);

    $labelsUrl = route('project.application.configuration', [
        'project_uuid' => $this->project->uuid,
        'environment_uuid' => $this->environment->uuid,
        'application_uuid' => $this->application->uuid,
    ]).'#container-labels-section';

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSee('Domains managed via labels')
        ->assertSee('href="'.$labelsUrl.'"', false)
        ->assertSee('Go to Container labels');
});

it('does not show the labels warning when Coolify manages labels', function () {
    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertDontSee('Domains managed via labels')
        ->assertDontSee('#container-labels-section', false);
});

it('lists existing domains as individual rows', function () {
    $this->application->update([
        'fqdn' => 'https://example.com,https://www.example.com,https://another.example.com,https://www.another.example.com',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSuccessful()
        ->assertSet('domainRows.0.url', 'https://example.com')
        ->assertSet('domainRows.1.url', 'https://www.example.com')
        ->assertSee('https://example.com')
        ->assertSee('https://www.example.com');
});

it('loads no domain favicon when HTTP basic auth protects the application', function () {
    $this->application->update(['fqdn' => 'https://example.com', 'is_http_basic_auth_enabled' => true]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSee('https://example.com')
        ->assertDontSee('https://example.com/favicon.ico', false);
});

it('shows the HTTP redirect control for HTTPS domains and persists changes', function () {
    $this->application->update(['fqdn' => 'https://app.example.com']);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSet('isForceHttpsEnabled', true)
        ->set('isForceHttpsEnabled', false)
        ->call('updateForceHttps')
        ->assertHasNoErrors();

    expect($this->application->settings->fresh()->is_force_https_enabled)->toBeFalse();
});

it('persists the redirect type and regenerates permanent redirect labels', function () {
    $this->application->update(['fqdn' => 'https://app.example.com']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSet('isPermanentRedirectEnabled', false)
        ->set('isPermanentRedirectEnabled', true)
        ->call('updatePermanentRedirect')
        ->assertHasNoErrors();

    $application = $this->application->fresh();

    expect($application->settings->is_permanent_redirect_enabled)->toBeTrue()
        ->and(base64_decode($application->custom_labels))->toContain('middlewares=redirect-to-https-permanent');
});

it('hides the HTTP redirect control for HTTP-only domains', function () {
    $this->application->update(['fqdn' => 'http://app.example.com']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertDontSee('Redirect HTTP to HTTPS');
});

it('shows the compose service redirect control in domain settings', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  api:\n    image: nginx:alpine\n",
        'docker_compose_domains' => json_encode([
            'api' => [
                'domain' => 'https://api.example.com,https://www.api.example.com',
                'redirect' => 'www',
            ],
        ]),
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSuccessful()
        ->assertSee('api')
        ->call('startEdit', 0)
        ->assertSee('www redirect');
});

it('shows dns entries when domains are managed through labels', function () {
    $this->application->settings->update([
        'is_container_label_readonly_enabled' => false,
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh(['settings'])])
        ->assertSuccessful()
        ->assertSee('DNS checks and records for this server')
        ->assertSee('Manual records');
});

it('lists dns entries for domains that still need dns and omits working configured hosts', function () {
    $this->application->update([
        'fqdn' => 'https://app.example.com,https://www.example.com,https://api.example.com',
        'domain_dns_statuses' => [
            'https://app.example.com' => [
                'status' => 'ok',
                'message' => 'OK',
                'expected_ip' => '203.0.113.10',
                'checked_at' => now()->toIso8601String(),
            ],
            'https://api.example.com' => [
                'status' => 'failed',
                'message' => 'Mismatch',
                'expected_ip' => '203.0.113.10',
                'checked_at' => now()->toIso8601String(),
            ],
        ],
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('openDnsRecordsModal')
        ->assertSet('showDnsRecordsModal', true);

    $names = collect($component->instance()->dnsRecordHints())->pluck('name')->all();

    expect($names)
        ->toContain('api.example.com')
        ->not->toContain('app.example.com');
});

it('does not use instance network addresses for dns entries on a remote server', function () {
    InstanceSettings::get()->update([
        'public_ipv4' => '198.51.100.20',
        'public_ipv6' => '2001:db8::20',
    ]);
    $this->application->update(['fqdn' => 'https://app.example.com']);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);
    $records = $component->instance()->dnsRecordHints();

    expect($records)->toBe([
        [
            'type' => 'A',
            'name' => 'app.example.com',
            'value' => '203.0.113.10',
        ],
    ]);
});

it('uses instance network addresses for dns entries on the localhost server', function () {
    InstanceSettings::get()->update([
        'public_ipv4' => '198.51.100.20',
        'public_ipv6' => '2001:db8::20',
    ]);
    $localhost = Server::factory()->create([
        'id' => 0,
        'team_id' => $this->team->id,
        'private_key_id' => $this->server->private_key_id,
        'ip' => 'localhost',
    ]);
    $destination = StandaloneDocker::withoutEvents(fn () => StandaloneDocker::forceCreate([
        'uuid' => (string) Str::uuid(),
        'name' => 'localhost-docker',
        'network' => 'coolify-localhost',
        'server_id' => $localhost->id,
    ]));
    $this->application->update([
        'destination_id' => $destination->id,
        'fqdn' => 'https://app.example.com',
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);

    expect($component->instance()->dnsRecordHints())->toBe([
        [
            'type' => 'A',
            'name' => 'app.example.com',
            'value' => '198.51.100.20',
        ],
        [
            'type' => 'AAAA',
            'name' => 'app.example.com',
            'value' => '2001:db8::20',
        ],
    ]);
});

it('shows cloudflare domain connect only on cloud with a key', function () {
    config([
        'constants.coolify.self_hosted' => false,
        'services.domain_connect.private_key' => null,
    ]);

    $key = openssl_pkey_new([
        'private_key_bits' => 2048,
        'private_key_type' => OPENSSL_KEYTYPE_RSA,
    ]);
    openssl_pkey_export($key, $privateKey);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertDontSee('Cloudflare');

    config(['services.domain_connect.private_key' => $privateKey]);

    $this->application->update(['fqdn' => 'https://app.example.com']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSee('Cloudflare')
        ->call('openCloudflareAutoconfigureModal')
        ->assertSet('showCloudflareAutoconfigureModal', true)
        ->assertSee('app.example.com')
        ->assertDontSee('Domain or hostname')
        ->call('applyCloudflareAutoconfigure')
        ->assertHasNoErrors()
        ->assertSet('showCloudflareAutoconfigureModal', false);
});

function enableCloudflareDomainConnectForTest(): void
{
    $key = openssl_pkey_new([
        'private_key_bits' => 2048,
        'private_key_type' => OPENSSL_KEYTYPE_RSA,
    ]);
    openssl_pkey_export($key, $privateKey);

    config([
        'constants.coolify.self_hosted' => false,
        'services.domain_connect.provider_id' => 'coolify.io',
        'services.domain_connect.service_id' => 'hosting',
        'services.domain_connect.key_id' => '_dcpubkeyv1',
        'services.domain_connect.private_key' => $privateKey,
    ]);
}

it('opens cloudflare domain connect with the public server ip', function () {
    enableCloudflareDomainConnectForTest();
    $this->application->update(['fqdn' => 'https://app.example.com']);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('openCloudflareAutoconfigureModal')
        ->assertSet('showCloudflareAutoconfigureModal', true)
        ->call('applyCloudflareAutoconfigure')
        ->assertNotDispatched('error');

    expect(collect($component->effects['xjs'] ?? [])->pluck('expression')->implode("\n"))
        ->toContain('dash.cloudflare.com')
        ->toContain('203.0.113.10');
});

it('does not start cloudflare domain connect for a server without a public ip', function () {
    enableCloudflareDomainConnectForTest();
    $this->server->update(['ip' => '10.221.1.11']);
    $this->application->update(['fqdn' => 'https://app.example.com']);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSet('serverIp', '10.221.1.11')
        ->call('openCloudflareAutoconfigureModal')
        ->assertDispatched('error', DnsRecordHints::NO_PUBLIC_ADDRESS_MESSAGE)
        ->assertSet('showCloudflareAutoconfigureModal', false)
        ->call('applyCloudflareAutoconfigure')
        ->assertDispatched('error', DnsRecordHints::NO_PUBLIC_ADDRESS_MESSAGE)
        ->assertSet('showCloudflareAutoconfigureModal', false);

    expect($component->effects['xjs'] ?? [])->toBeEmpty();
});

it('uses only a public address for cloudflare domain connect on localhost', function () {
    enableCloudflareDomainConnectForTest();
    InstanceSettings::get()->update(['public_ipv4' => '198.51.100.20']);
    $localhost = Server::factory()->create([
        'id' => 0,
        'team_id' => $this->team->id,
        'private_key_id' => $this->server->private_key_id,
        'ip' => 'localhost',
    ]);
    $destination = StandaloneDocker::withoutEvents(fn () => StandaloneDocker::forceCreate([
        'uuid' => (string) Str::uuid(),
        'name' => 'localhost-docker',
        'network' => 'coolify-localhost',
        'server_id' => $localhost->id,
    ]));
    $this->application->update([
        'destination_id' => $destination->id,
        'fqdn' => 'https://app.example.com',
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('applyCloudflareAutoconfigure')
        ->assertNotDispatched('error');

    expect(collect($component->effects['xjs'] ?? [])->pluck('expression')->implode("\n"))
        ->toContain('198.51.100.20');
});

it('adds a domain to the application', function () {
    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomain', 'https://app.example.com')
        ->call('addDomain')
        ->assertHasNoErrors()
        ->assertSet('addDomainDnsFailed', false)
        ->assertDispatched('success', 'Domain added. DNS check started.')
        ->assertDispatched('close-modal');

    $this->application->refresh();

    expect(explode(',', (string) $this->application->fqdn))
        ->toBe(['https://app.example.com', 'https://www.app.example.com']);
});

it('does not dispatch configure dns jobs when the server ip is missing or invalid', function () {
    Queue::fake();

    $this->server->update(['ip' => 'not-an-ip']);

    $token = IntegrationToken::factory()->for($this->team)->create([
        'provider' => 'cloudflare',
        'capabilities' => ['dns'],
    ]);
    DnsProviderZone::factory()->for($token)->create(['name' => 'example.com']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomain', 'https://app.example.com')
        ->call('addDomain')
        ->assertHasNoErrors()
        ->assertNotDispatched('error');

    expect(explode(',', (string) $this->application->fresh()->fqdn))
        ->toContain('https://app.example.com');

    Queue::assertNotPushed(ConfigureDnsRecordJob::class);
});

it('composes the complete port on the server without duplicating an existing www domain', function () {
    $this->application->update(['fqdn' => 'https://www.example.com:3000']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomainParts.host', 'example.com')
        ->set('newDomainParts.port', '3000')
        ->call('addDomain')
        ->assertHasNoErrors()
        ->assertDispatched('success');

    $application = $this->application->fresh();

    expect(explode(',', (string) $application->fqdn))->toBe([
        'https://www.example.com',
        'https://example.com',
    ])->and($application->domain_port_overrides)->toBe([
        'https://www.example.com' => 3000,
        'https://example.com' => 3000,
    ]);
});

it('adds multiple domains without replacing existing ones', function () {
    $this->application->update([
        'fqdn' => 'https://app.example.com',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomain', 'https://api.example.com')
        ->call('addDomain')
        ->assertHasNoErrors();

    $this->application->refresh();

    expect(explode(',', (string) $this->application->fqdn))
        ->toContain('https://app.example.com')
        ->toContain('https://api.example.com');
});

it('saves a domain before checking dns in a separate request', function () {
    Queue::fake();

    $settings = InstanceSettings::get();
    $settings->is_dns_validation_enabled = true;
    $settings->save();

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomain', 'https://this-domain-should-not-resolve-for-coolify-tests.invalid')
        ->call('addDomain')
        ->assertSet('addDomainDnsFailed', false)
        ->assertSet('domainRows.0.dns_status', 'checking')
        ->assertDispatched('success')
        ->assertDispatched('close-modal');

    $this->application->refresh();
    expect(explode(',', (string) $this->application->fqdn))->toBe([
        'https://this-domain-should-not-resolve-for-coolify-tests.invalid',
        'https://www.this-domain-should-not-resolve-for-coolify-tests.invalid',
    ]);

    expect($this->application->domain_dns_statuses['https://this-domain-should-not-resolve-for-coolify-tests.invalid']['status'] ?? null)
        ->toBe('checking');

    Queue::assertPushed(CheckDomainDnsJob::class, 2);

    $jobs = Queue::pushed(CheckDomainDnsJob::class);

    expect($jobs->pluck('statusKey')->all())->toEqualCanonicalizing([
        'https://this-domain-should-not-resolve-for-coolify-tests.invalid',
        'https://www.this-domain-should-not-resolve-for-coolify-tests.invalid',
    ])->and($jobs->pluck('checkId')->unique())->toHaveCount(2);
});

it('resets the dns gate when the domain input changes', function () {
    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('addDomainDnsFailed', true)
        ->set('forceSaveDns', true)
        ->set('newDomain', 'https://another.example.com')
        ->assertSet('addDomainDnsFailed', false)
        ->assertSet('forceSaveDns', false);
});

it('updates a domain in place via modal', function () {
    $this->application->update([
        'fqdn' => 'https://old.example.com,https://keep.example.com',
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 0)
        ->assertSet('showEditDomainModal', true)
        ->assertSet('editingDomain', 'https://old.example.com')
        ->set('editingDomainParts.scheme', 'https')
        ->set('editingDomainParts.host', 'new.example.com')
        ->call('updateDomain')
        ->assertHasNoErrors()
        ->assertSet('showEditDomainModal', false)
        ->assertDispatched('edit-domain-saved')
        ->assertDispatched('success')
        ->assertNotDispatched('error');

    $this->application->refresh();

    expect($this->application->fqdn)->toBe('https://new.example.com,https://keep.example.com');
});

it('saves an edited domain and records its dns result without a confirmation gate', function () {
    $settings = InstanceSettings::get();
    $settings->is_dns_validation_enabled = true;
    $settings->save();

    $this->application->update([
        'fqdn' => 'https://old.example.com',
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 0)
        ->set('editingDomainParts.scheme', 'https')
        ->set('editingDomainParts.host', 'this-domain-should-not-resolve-for-coolify-tests.invalid')
        ->call('updateDomain')
        ->assertSet('editDomainDnsFailed', false)
        ->assertSet('showEditDomainModal', false)
        ->assertDispatched('success');

    $this->application->refresh();
    expect($this->application->fqdn)->toBe('https://this-domain-should-not-resolve-for-coolify-tests.invalid')
        ->and($this->application->domain_dns_statuses['https://this-domain-should-not-resolve-for-coolify-tests.invalid']['status'] ?? null)
        ->toBe('failed');
});

it('removes a domain', function () {
    $this->application->update([
        'fqdn' => 'https://app.example.com,https://www.example.com',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('removeDomain', 0)
        ->assertDispatched('success');

    $this->application->refresh();

    expect($this->application->fqdn)->toBe('https://www.example.com');
});

it('removes consecutive domains by stable row identity after indexes change', function () {
    $this->application->update([
        'fqdn' => 'https://first.example.com,https://second.example.com,https://third.example.com',
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);

    $component
        ->call('removeDomainByKey', hash('sha256', 'https://first.example.com|'))
        ->call('removeDomainByKey', hash('sha256', 'https://second.example.com|'))
        ->assertDispatched('success');

    expect($this->application->fresh()->fqdn)->toBe('https://third.example.com');
});

it('deletes the managed dns record when removing a domain by key with deleteManagedDns', function () {
    $this->application->update(['fqdn' => 'https://app.example.com']);

    $token = IntegrationToken::factory()->for($this->team)->create([
        'provider' => 'cloudflare',
        'token' => 'secret',
    ]);
    $zone = DnsProviderZone::factory()->for($token)->create([
        'provider_zone_id' => 'zone-1',
        'name' => 'example.com',
    ]);
    $record = ManagedDnsRecord::factory()->owned()->create([
        'team_id' => $this->team->id,
        'integration_token_id' => $token->id,
        'dns_provider_zone_id' => $zone->id,
        'provider_record_id' => 'record-1',
        'type' => 'A',
        'name' => 'app.example.com',
        'content' => '203.0.113.10',
    ]);
    $record->addReference($this->application);

    Http::fake(['https://api.cloudflare.com/client/v4/zones/zone-1/dns_records/record-1' => Http::sequence()
        ->push(['success' => true, 'result' => [
            'id' => 'record-1',
            'type' => 'A',
            'name' => 'app.example.com',
            'content' => '203.0.113.10',
            'comment' => $record->ownershipComment(),
        ]])
        ->push(['success' => true, 'result' => ['id' => 'record-1']])]);

    $domainKey = hash('sha256', 'https://app.example.com|');

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('removeDomainByKey', $domainKey, '', ['deleteManagedDns'])
        ->assertDispatched('success');

    expect($this->application->fresh()->fqdn)->toBeNull()
        ->and(ManagedDnsRecord::query()->find($record->id))->toBeNull();
});

it('leaves the managed dns record when removing a domain by key without deleteManagedDns', function () {
    $this->application->update(['fqdn' => 'https://app.example.com']);

    $token = IntegrationToken::factory()->for($this->team)->create([
        'provider' => 'cloudflare',
        'token' => 'secret',
    ]);
    $zone = DnsProviderZone::factory()->for($token)->create([
        'provider_zone_id' => 'zone-1',
        'name' => 'example.com',
    ]);
    $record = ManagedDnsRecord::factory()->create([
        'team_id' => $this->team->id,
        'integration_token_id' => $token->id,
        'dns_provider_zone_id' => $zone->id,
        'provider_record_id' => 'record-1',
        'type' => 'A',
        'name' => 'app.example.com',
        'content' => '203.0.113.10',
    ]);

    $domainKey = hash('sha256', 'https://app.example.com|');

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('removeDomainByKey', $domainKey, '')
        ->assertDispatched('success');

    expect($this->application->fresh()->fqdn)->toBeNull()
        ->and(ManagedDnsRecord::query()->find($record->id))->not->toBeNull();
});

it('does not revalidate dns on remaining domains when removing one', function () {
    $settings = InstanceSettings::get();
    $settings->is_dns_validation_enabled = true;
    $settings->save();

    $this->application->update([
        'fqdn' => 'https://keep-this-should-not-resolve-for-coolify-tests.invalid,https://remove-this-should-not-resolve-for-coolify-tests.invalid',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('removeDomain', 1)
        ->assertDispatched('success')
        ->assertNotDispatched('error');

    $this->application->refresh();

    expect($this->application->fqdn)->toBe('https://keep-this-should-not-resolve-for-coolify-tests.invalid');
});

it('sets redirect direction when www domain exists', function () {
    $this->application->update([
        'fqdn' => 'https://example.com,https://www.example.com',
        'redirect' => 'both',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('redirect', 'www')
        ->call('setRedirect')
        ->assertDispatched('success');

    $this->application->refresh();

    expect($this->application->redirect)->toBe('www');
});

it('auto-adds missing www counterpart as a normal domain when setting www redirect', function () {
    $this->application->update([
        'fqdn' => 'https://example.com',
        'redirect' => 'both',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('redirect', 'www')
        ->call('setRedirect')
        ->assertDispatched('success')
        ->assertSet('domainRows.0.is_suggested', false)
        ->assertSet('domainRows.1.is_suggested', false)
        ->assertSet('domainRows.0.url', 'https://example.com')
        ->assertSet('domainRows.1.url', 'https://www.example.com')
        ->assertSet('domainRows.1.checked_at', fn (?string $checkedAt): bool => filled($checkedAt));

    $this->application->refresh();

    expect($this->application->redirect)->toBe('www')
        ->and(explode(',', (string) $this->application->fqdn))
        ->toContain('https://example.com')
        ->toContain('https://www.example.com');
});

it('does not re-add a removed www counterpart on page load when redirect is www', function () {
    $this->application->update([
        'fqdn' => 'https://asd.hu',
        'redirect' => 'www',
    ]);

    // Mount alone must not re-add missing pairs (would undo deletes).
    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSet('domainRows.0.url', 'https://asd.hu');

    expect(explode(',', (string) $this->application->fresh()->fqdn))
        ->toContain('https://asd.hu')
        ->not->toContain('https://www.asd.hu');
});

it('keeps a domain removed when its www counterpart remains and redirect is www', function () {
    $this->application->update([
        'fqdn' => 'https://asd.hu,https://www.asd.hu',
        'redirect' => 'www',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('removeDomain', 0)
        ->assertDispatched('success');

    $this->application->refresh();

    expect(explode(',', (string) $this->application->fqdn))
        ->toContain('https://www.asd.hu')
        ->not->toContain('https://asd.hu');
});

it('auto-adds www pair when adding a domain while redirect is www', function () {
    $settings = InstanceSettings::get();
    $settings->is_dns_validation_enabled = false;
    $settings->save();

    $this->application->update([
        'fqdn' => null,
        'redirect' => 'www',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomain', 'https://app.example.com')
        ->call('addDomain')
        ->assertHasNoErrors()
        ->assertDispatched('success');

    $this->application->refresh();

    expect(explode(',', (string) $this->application->fqdn))
        ->toContain('https://app.example.com')
        ->toContain('https://www.app.example.com');
});

it('auto-adds the suggested www pair when adding a domain with both directions', function () {
    $settings = InstanceSettings::get();
    $settings->is_dns_validation_enabled = false;
    $settings->save();

    $this->application->update([
        'fqdn' => null,
        'redirect' => 'both',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomain', 'https://app.example.com')
        ->call('addDomain')
        ->assertHasNoErrors()
        ->assertDispatched('success');

    expect(explode(',', (string) $this->application->fresh()->fqdn))
        ->toContain('https://app.example.com')
        ->toContain('https://www.app.example.com');
});

it('appends a generated domain without replacing existing domains', function () {
    $this->application->update([
        'fqdn' => 'https://existing.example.com,https://www.existing.example.com',
        'redirect' => 'both',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('generateDomain')
        ->assertDispatched('success')
        ->assertNotDispatched('error');

    $domains = explode(',', (string) $this->application->fresh()->fqdn);

    expect($domains)
        ->toContain('https://existing.example.com')
        ->toContain('https://www.existing.example.com')
        ->toHaveCount(3);
});

it('auto-adds missing non-www counterpart as a normal domain when setting non-www redirect', function () {
    $this->application->update([
        'fqdn' => 'https://www.example.com',
        'redirect' => 'both',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('redirect', 'non-www')
        ->call('setRedirect')
        ->assertDispatched('success');

    $this->application->refresh();

    expect($this->application->redirect)->toBe('non-www')
        ->and(explode(',', (string) $this->application->fqdn))
        ->toContain('https://www.example.com')
        ->toContain('https://example.com');
});

it('saves redirect after confirming a conflict for an auto-added www pair', function () {
    Application::factory()->create([
        'uuid' => (string) Str::uuid(),
        'name' => 'WWW Taken App',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'fqdn' => 'https://www.example.com',
        'build_pack' => 'nixpacks',
    ]);

    $this->application->update([
        'fqdn' => 'https://example.com',
        'redirect' => 'both',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('redirect', 'www')
        ->call('setRedirect')
        ->assertSet('showDomainConflictModal', true)
        ->assertSet('pendingAction', 'redirect')
        ->call('confirmDomainUsage')
        ->assertSet('showDomainConflictModal', false)
        ->assertSet('pendingAction', null)
        ->assertDispatched('success');

    $this->application->refresh();

    expect($this->application->redirect)->toBe('www')
        ->and(explode(',', (string) $this->application->fqdn))
        ->toContain('https://example.com')
        ->toContain('https://www.example.com');
});

it('marks dns status as skipped when dns validation is disabled', function () {
    $this->application->update([
        'fqdn' => 'https://app.example.com',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('checkAllDns')
        ->assertSet('domainRows.0.dns_status', 'checking')
        ->call('pollDnsChecks')
        ->assertSet('domainRows.0.dns_status', 'skipped');

    $this->application->refresh();
    $statuses = $this->application->domain_dns_statuses;
    expect($statuses)->toBeArray()
        ->and($statuses['https://app.example.com']['status'] ?? null)->toBe('skipped');
});

it('prevents members from running dns check actions', function (string $action, array $parameters) {
    $this->team->members()->updateExistingPivot($this->user->id, ['role' => 'member']);
    $this->actingAs($this->user->fresh());
    $this->application->update([
        'fqdn' => 'https://app.example.com',
        'domain_dns_statuses' => null,
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call($action, ...$parameters)
        ->assertForbidden();

    expect($this->application->fresh()->domain_dns_statuses)->toBeNull();
})->with([
    'all domains' => ['checkAllDns', []],
    'single domain' => ['checkDomainDns', [0]],
]);

it('hides dns check buttons from members', function () {
    $this->team->members()->updateExistingPivot($this->user->id, ['role' => 'member']);
    $this->actingAs($this->user->fresh());
    $this->application->update(['fqdn' => 'https://app.example.com']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertDontSee('Recheck DNS')
        ->assertDontSee('Check DNS');
});

function openDnsProviderModalWithZone(Team $team, Application $application): mixed
{
    $token = IntegrationToken::factory()->for($team)->create(['provider' => 'cloudflare', 'name' => 'Cloudflare', 'token' => 'secret']);
    DnsProviderZone::factory()->for($token)->create(['provider_zone_id' => 'zone-1', 'name' => 'example.com']);
    $application->update(['fqdn' => 'https://app.example.com']);

    return Livewire::test(Domains::class, ['application' => $application->fresh()])->call('openDnsProviderModal');
}

it('disables create dns record for members and hides replace confirmation', function () {
    Http::fake(['https://api.cloudflare.com/client/v4/zones/zone-1/dns_records?*' => Http::response([
        'success' => true,
        'result' => [['id' => 'rec-1', 'type' => 'A', 'name' => 'app.example.com', 'content' => '198.51.100.10']],
    ])]);
    $setRole = function (string $role): void {
        $this->team->members()->updateExistingPivot($this->user->id, ['role' => $role]);
        $this->actingAs($this->user->fresh());
    };

    // The owner opens the DNS dialog, then becomes a member while the page is still open.
    $createPage = openDnsProviderModalWithZone($this->team, $this->application);
    $setRole('member');
    expect($createPage->call('$refresh')->html())->toContain('Create DNS record')
        ->toMatch('/<button[^>]*\sdisabled(?:[=\s>])[^>]*>.*?Create DNS record/s');

    $setRole('owner');
    $replacePage = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('openDnsProviderModal')
        ->call('createManagedDnsRecord', 'app.example.com', DnsProviderZone::query()->value('id'));
    $setRole('member');
    expect($replacePage->call('$refresh')->html())->toContain('Currently 198.51.100.10')
        ->toMatch('/<button[^>]*\sdisabled(?:[=\s>])[^>]*>.*?Replace record/s');
});

it('shows create dns record enabled for owners', function () {
    $html = openDnsProviderModalWithZone($this->team, $this->application)->html();

    expect($html)->toContain('Create DNS record')
        ->not->toMatch('/<button[^>]*\sdisabled(?:[=\s>])[^>]*>.*?Create DNS record/s');
});

it('loads persisted dns status on page load', function () {
    $this->application->update([
        'fqdn' => 'https://app.example.com',
        'domain_dns_statuses' => [
            'https://app.example.com' => [
                'status' => 'failed',
                'message' => 'DNS does not point to 203.0.113.10.',
                'expected_ip' => '203.0.113.10',
                'checked_at' => now()->subHour()->toIso8601String(),
            ],
        ],
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSet('domainRows.0.dns_status', 'failed')
        ->assertSet('domainRows.0.dns_message', 'DNS does not point to 203.0.113.10.')
        ->assertSee('DNS mismatch')
        ->assertDontSee('DNS does not point to 203.0.113.10.')
        ->call('openDnsRecordsModal')
        ->assertSet('showDnsRecordsModal', true);
});

it('shows dns mismatches before other domain entries', function () {
    $this->application->update([
        'fqdn' => 'https://healthy.example.com,https://broken.example.com',
        'domain_dns_statuses' => [
            'https://healthy.example.com' => ['status' => 'ok', 'message' => 'OK'],
            'https://broken.example.com' => ['status' => 'failed', 'message' => 'Mismatch'],
        ],
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSet('domainRows.0.url', 'https://broken.example.com')
        ->assertSet('domainRows.0.dns_status', 'failed')
        ->assertSet('domainRows.1.url', 'https://healthy.example.com');
});

it('hides dns message text when dns status is ok', function () {
    $this->application->update([
        'fqdn' => 'https://app.example.com',
        'domain_dns_statuses' => [
            'https://app.example.com' => [
                'status' => 'ok',
                'message' => 'DNS points to 203.0.113.10 (or Cloudflare).',
                'expected_ip' => '203.0.113.10',
                'checked_at' => now()->toIso8601String(),
            ],
        ],
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSet('domainRows.0.dns_status', 'ok')
        ->assertSee('DNS matches')
        ->assertDontSee('DNS points to 203.0.113.10')
        ->assertDontSee('Last checked');
});

it('persists dns status after checking a domain', function () {
    $settings = InstanceSettings::get();
    $settings->is_dns_validation_enabled = true;
    $settings->save();

    $domain = 'https://this-domain-should-not-resolve-for-coolify-tests.invalid';
    $this->application->update([
        'fqdn' => $domain,
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('checkDomainDns', 0)
        ->call('pollDnsChecks')
        ->assertSet('domainRows.0.dns_status', 'failed');

    $this->application->refresh();
    $entry = $this->application->domain_dns_statuses[$domain] ?? null;

    expect($entry)->toBeArray()
        ->and($entry['status'] ?? null)->toBe('failed')
        ->and($entry['checked_at'] ?? null)->not->toBeNull();
});

it('polls a queued dns check and notifies about a mismatch', function () {
    $domain = 'https://app.example.com';
    $this->application->update([
        'fqdn' => $domain,
        'domain_dns_statuses' => [
            $domain => [
                'status' => 'checking',
                'message' => 'Checking DNS...',
                'expected_ip' => '203.0.113.10',
                'checked_at' => null,
            ],
        ],
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSee('Checking DNS...')
        ->assertSee('wire:poll.2000ms="pollDnsChecks"', false);

    $this->application->update([
        'domain_dns_statuses' => [
            $domain => [
                'status' => 'failed',
                'message' => 'Required DNS record type A pointing to 203.0.113.10',
                'expected_ip' => '203.0.113.10',
                'checked_at' => now()->toIso8601String(),
            ],
        ],
    ]);

    $component->call('pollDnsChecks')
        ->assertSet('domainRows.0.dns_status', 'failed')
        ->assertDispatched('error', 'DNS is not configured for app.example.com. Review the required DNS record. If you changed it recently, DNS propagation can take some time, so please try again later.');
});

it('does not overwrite a completed queued dns result with stale checking state', function () {
    $domain = 'https://app.example.com';
    $this->application->update([
        'fqdn' => $domain,
        'domain_dns_statuses' => [
            $domain => [
                'status' => 'checking',
                'message' => 'Checking DNS...',
                'expected_ip' => '203.0.113.10',
                'checked_at' => null,
            ],
        ],
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);

    $this->application->update([
        'domain_dns_statuses' => [
            $domain => [
                'status' => 'ok',
                'message' => 'DNS looks correct.',
                'expected_ip' => '203.0.113.10',
                'checked_at' => now()->toIso8601String(),
            ],
        ],
    ]);

    $method = new ReflectionMethod($component->instance(), 'persistDomainDnsStatuses');
    $method->invoke($component->instance());

    expect($this->application->fresh()->domain_dns_statuses[$domain]['status'])->toBe('ok');
});

it('does not overwrite a newer queued dns check with stale completed component state', function () {
    $domain = 'https://app.example.com';
    $status = [
        'status' => 'ok',
        'message' => 'DNS looks correct.',
        'expected_ip' => '203.0.113.10',
        'checked_at' => null,
        'check_id' => null,
    ];
    $this->application->update([
        'fqdn' => $domain,
        'domain_dns_statuses' => [$domain => $status],
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);

    $status['check_id'] = 'newer-check';
    $this->application->update(['domain_dns_statuses' => [$domain => $status]]);

    $method = new ReflectionMethod($component->instance(), 'persistDomainDnsStatuses');
    $method->invoke($component->instance());

    expect($this->application->fresh()->domain_dns_statuses[$domain]['check_id'])->toBe('newer-check');
});

it('resolves hostname server addresses to a real ip for dns messages', function () {
    $this->server->update(['ip' => 'localhost']);
    $this->application->update([
        'fqdn' => 'https://app.example.com',
    ]);

    // Enable DNS validation so checkAllDns produces ok/failed messages (not skipped).
    // Update the once()-cached model instance so subsequent instanceSettings() calls see it.
    $settings = InstanceSettings::get();
    $settings->is_dns_validation_enabled = true;
    $settings->save();

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);

    $resolvedIp = $component->get('serverIp');

    expect($component->get('serverIpConfigured'))->toBe('localhost')
        ->and($resolvedIp)->not->toBe('localhost')
        ->and(filter_var($resolvedIp, FILTER_VALIDATE_IP))->not->toBeFalse()
        ->and($component->get('domainRows.0.expected_ip'))->toBe($resolvedIp);

    $component->call('checkAllDns')->call('pollDnsChecks');

    $message = $component->get('domainRows.0.dns_message');
    $recordType = dnsRecordTypeForIp($resolvedIp);

    // Failed checks show required DNS record guidance; ok checks mention the hostname label.
    if ($component->get('domainRows.0.dns_status') === 'failed') {
        expect($message)->toBe("Required DNS record type {$recordType} pointing to {$resolvedIp}")
            ->and($message)->not->toContain('CNAME');
    } else {
        expect($message)->toContain($resolvedIp)
            ->and($message)->toContain('localhost');
    }
});

it('uses short aaaa guidance when the server ip is ipv6', function () {
    $this->server->update(['ip' => '2001:db8::10']);
    $this->application->update([
        'fqdn' => 'https://this-domain-should-not-resolve-for-coolify-aaaa.invalid',
    ]);

    $settings = InstanceSettings::get();
    $settings->is_dns_validation_enabled = true;
    $settings->save();

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('checkDomainDns', 0)
        ->call('pollDnsChecks');

    expect($component->get('serverIp'))->toBe('2001:db8::10')
        ->and($component->get('domainRows.0.dns_message'))->toBe('Required DNS record type AAAA pointing to 2001:db8::10');
});

it('uses short a-record guidance for compose applications', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n",
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://compose-dns-test.invalid'],
        ]),
        'fqdn' => null,
    ]);

    $settings = InstanceSettings::get();
    $settings->is_dns_validation_enabled = true;
    $settings->save();

    $this->server->update(['ip' => '172.16.0.3']);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('checkDomainDns', 0)
        ->call('pollDnsChecks');

    expect($component->get('domainRows.0.dns_message'))->toBe('Required DNS record type A pointing to 172.16.0.3')
        ->and($component->get('domainRows.0.dns_status'))->toBe('failed');
});

it('normalizes domains before saving', function () {
    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomain', 'HTTPS://App.Example.COM/Path')
        ->call('addDomain')
        ->assertHasNoErrors();

    $this->application->refresh();

    expect(explode(',', (string) $this->application->fqdn))->toBe([
        ValidationPatterns::normalizeApplicationDomains('HTTPS://App.Example.COM/Path'),
        'https://www.app.example.com/Path',
    ]);
});

it('does not suggest a missing www counterpart', function () {
    $this->application->update([
        'fqdn' => 'https://example.com',
        'redirect' => 'both',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSet('domainRows.0.url', 'https://example.com')
        ->assertSet('domainRows.0.is_suggested', false)
        ->assertCount('domainRows', 1)
        ->assertDontSee('Not configured yet.')
        ->assertDontSee('https://www.example.com');
});

it('does not persist redirect until Set Direction saves', function () {
    $this->application->update([
        'fqdn' => 'https://example.com',
        'redirect' => 'both',
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('redirect', 'www');

    expect($this->application->fresh()->redirect)->toBe('both');

    $component
        ->call('setRedirect')
        ->assertDispatched('success');

    $this->application->refresh();
    expect($this->application->redirect)->toBe('www')
        ->and(explode(',', (string) $this->application->fqdn))
        ->toContain('https://example.com')
        ->toContain('https://www.example.com');
});

it('does not persist compose service redirect until Set Direction is called', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n",
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://web.example.com', 'redirect' => 'both'],
        ]),
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('isCompose', true)
        ->set('composeServices', ['web'])
        ->set('serviceRedirects.web', 'www');

    $this->application->refresh();
    $domains = json_decode($this->application->docker_compose_domains, true);

    expect(data_get($domains, 'web.redirect'))->toBe('both');
});

it('preserves per-service redirect when compose domains are updated through the api', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n",
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://old.example.com', 'redirect' => 'both'],
        ]),
    ]);

    $plainTextToken = Str::random(40);
    $token = $this->user->tokens()->create([
        'name' => 'compose-domain-redirect-test',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => ['*'],
        'team_id' => $this->team->id,
    ]);
    auth()->logout();

    $this->withToken($token->getKey().'|'.$plainTextToken)
        ->patchJson("/api/v1/applications/{$this->application->uuid}", [
            'docker_compose_domains' => [[
                'name' => 'web',
                'domain' => 'https://new.example.com',
                'redirect' => 'www',
            ]],
        ])
        ->assertOk();

    $domains = json_decode($this->application->fresh()->docker_compose_domains, true);

    expect($domains['web'])->toBe([
        'domain' => 'https://new.example.com',
        'redirect' => 'www',
    ]);
});

it('preserves omitted compose redirects while allowing explicit null', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n",
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://old.example.com', 'redirect' => 'both'],
        ]),
    ]);

    $plainTextToken = Str::random(40);
    $token = $this->user->tokens()->create([
        'name' => 'legacy-compose-domain-test',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => ['*'],
        'team_id' => $this->team->id,
    ]);
    auth()->logout();

    $this->withToken($token->getKey().'|'.$plainTextToken)
        ->patchJson("/api/v1/applications/{$this->application->uuid}", [
            'docker_compose_domains' => [[
                'name' => 'web',
                'domain' => 'https://new.example.com',
            ]],
        ])
        ->assertOk();

    $domains = json_decode($this->application->fresh()->docker_compose_domains, true);

    expect($domains['web'])->toBe([
        'domain' => 'https://new.example.com',
        'redirect' => 'both',
    ]);

    $this->withToken($token->getKey().'|'.$plainTextToken)
        ->patchJson("/api/v1/applications/{$this->application->uuid}", [
            'docker_compose_domains' => [[
                'name' => 'web',
                'domain' => 'https://new.example.com',
                'redirect' => null,
            ]],
        ])
        ->assertOk();

    $domains = json_decode($this->application->fresh()->docker_compose_domains, true);

    expect($domains['web'])->toBe([
        'domain' => 'https://new.example.com',
    ]);
});

it('sets redirect for compose services whose names contain dots', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'docker_compose_raw' => "services:\n  api:\n    image: node:alpine\n  api.test:\n    image: nginx:alpine\n",
        'docker_compose_domains' => json_encode([
            'api' => ['domain' => 'https://api.example.com', 'redirect' => 'both'],
            'api.test' => ['domain' => 'https://api-test.example.com', 'redirect' => 'both'],
        ]),
    ]);

    $wireKey = str_replace('.', '__dot__', 'api.test');

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('isCompose', true)
        ->set('composeServices', ['api', 'api.test'])
        ->set("serviceRedirects.{$wireKey}", 'non-www')
        ->call('setServiceRedirect', 'api.test')
        ->assertHasNoErrors()
        ->assertDispatched('success');

    $this->application->refresh();
    $domains = json_decode($this->application->docker_compose_domains, true);

    expect($domains['api.test']['redirect'] ?? null)->toBe('non-www')
        ->and($domains['api']['redirect'] ?? null)->toBe('both')
        // api remains a string-valued sibling, not nested by the dotted service binding
        ->and($domains['api']['domain'] ?? null)->toBe('https://api.example.com');
});

it('accepts service names wrapped in quotes from modal-confirmation', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'docker_compose_raw' => "services:\n  api:\n    image: nginx:alpine\n",
        'docker_compose_domains' => json_encode([
            'api' => ['domain' => 'https://api.example.com', 'redirect' => 'both'],
        ]),
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('isCompose', true)
        ->set('composeServices', ['api'])
        ->set('serviceRedirects.api', 'www')
        // modal-confirmation historically passed quoted string params + empty password
        ->call('setServiceRedirect', '"api"', '')
        ->assertHasNoErrors()
        ->assertDispatched('success');

    $this->application->refresh();
    $domains = json_decode($this->application->docker_compose_domains, true);

    expect($domains['api']['redirect'] ?? null)->toBe('www')
        ->and(explode(',', (string) ($domains['api']['domain'] ?? '')))
        ->toContain('https://api.example.com')
        ->toContain('https://www.api.example.com');
});

it('auto-adds www pair for compose sslip domains when setting redirect', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'docker_compose_raw' => "services:\n  api:\n    image: nginx:alpine\n",
        'docker_compose_domains' => json_encode([
            'api' => [
                'domain' => 'http://api-docker-compose.127.0.0.1.sslip.io',
                'redirect' => 'both',
            ],
        ]),
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('isCompose', true)
        ->set('composeServices', ['api'])
        ->set('serviceRedirects.api', 'www')
        ->call('setServiceRedirect', 'api')
        ->assertHasNoErrors()
        ->assertDispatched('success');

    $this->application->refresh();
    $domains = json_decode($this->application->docker_compose_domains, true);
    $apiDomains = explode(',', (string) ($domains['api']['domain'] ?? ''));

    expect($domains['api']['redirect'] ?? null)->toBe('www')
        ->and($apiDomains)->toContain('http://api-docker-compose.127.0.0.1.sslip.io')
        ->and($apiDomains)->toContain('http://www.api-docker-compose.127.0.0.1.sslip.io');
});

it('recovers when serviceRedirects.api is corrupted to a nested array by dotted service names', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'docker_compose_raw' => "services:\n  api:\n    image: node:alpine\n  api.test:\n    image: nginx:alpine\n",
        'docker_compose_domains' => json_encode([
            'api' => ['domain' => 'https://api.example.com', 'redirect' => 'both'],
            'api.test' => ['domain' => 'https://api-test.example.com', 'redirect' => 'both'],
        ]),
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('isCompose', true)
        ->set('composeServices', ['api', 'api.test'])
        // Simulate broken nested state from wire:model="serviceRedirects.api.test"
        ->set('serviceRedirects', [
            'api' => ['test' => 'www'],
            'api__dot__test' => 'both',
        ])
        ->set('serviceRedirects.api', 'www')
        ->call('setServiceRedirect', 'api')
        ->assertHasNoErrors()
        ->assertDispatched('success');

    $this->application->refresh();
    $domains = json_decode($this->application->docker_compose_domains, true);

    expect($domains['api']['redirect'] ?? null)->toBe('www')
        ->and(explode(',', (string) ($domains['api']['domain'] ?? '')))
        ->toContain('https://www.api.example.com');
});

it('saves after confirming a domain conflict on add', function () {
    Application::factory()->create([
        'uuid' => (string) Str::uuid(),
        'name' => 'Conflicting App',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'fqdn' => 'https://shared.example.com',
        'build_pack' => 'nixpacks',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomain', 'https://shared.example.com')
        ->call('addDomain')
        ->assertSet('showDomainConflictModal', true)
        ->assertSet('pendingAction', 'add')
        ->assertSet('forceSaveDomains', false)
        ->call('confirmDomainUsage')
        ->assertSet('showDomainConflictModal', false)
        ->assertSet('forceSaveDomains', false)
        ->assertSet('pendingAction', null)
        ->assertDispatched('success');

    expect(explode(',', (string) $this->application->fresh()->fqdn))->toBe([
        'https://shared.example.com',
        'https://www.shared.example.com',
    ]);
});

it('warns when adding a domain used by a docker compose application', function () {
    Application::factory()->create([
        'uuid' => (string) Str::uuid(),
        'name' => 'Compose Conflict App',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'fqdn' => null,
        'build_pack' => 'dockercompose',
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://compose-taken.example.com', 'redirect' => 'both'],
        ]),
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomain', 'https://compose-taken.example.com')
        ->call('addDomain')
        ->assertSet('showDomainConflictModal', true)
        ->assertSet('domainConflicts.0.service_name', 'web')
        ->assertSet('pendingAction', 'add');

    expect($this->application->fresh()->fqdn)->toBeNull();
});

it('warns when a compose domain uses a different scheme', function () {
    Application::factory()->create([
        'uuid' => (string) Str::uuid(),
        'name' => 'HTTP Compose Conflict App',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'fqdn' => null,
        'build_pack' => 'dockercompose',
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'http://scheme-conflict.example.com', 'redirect' => 'both'],
        ]),
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomain', 'https://scheme-conflict.example.com')
        ->call('addDomain')
        ->assertSet('showDomainConflictModal', true)
        ->assertSet('domainConflicts.0.service_name', 'web');

    expect($this->application->fresh()->fqdn)->toBeNull();
});

it('shows the compose service name in the domain conflict modal', function () {
    $html = Blade::render(
        '<x-domain-conflict-modal :conflicts="$conflicts" :show-modal="true" />',
        ['conflicts' => [[
            'domain' => 'https://compose-taken.example.com',
            'resource_name' => 'Compose Conflict App',
            'resource_link' => '#',
            'resource_type' => 'application',
            'service_name' => 'web',
        ]]],
    );

    expect($html)->toContain('(application: web)');
});

it('does not link a hidden resource in the domain conflict modal', function () {
    $html = Blade::render(
        '<x-domain-conflict-modal :conflicts="$conflicts" :show-modal="true" />',
        ['conflicts' => [hiddenDomainConflict('https://hidden-taken.example.com', 'application')]],
    );

    expect($html)->toContain('<strong>another resource</strong>')
        ->not->toContain('href=""');
});

it('checks each domain configured for one docker compose service', function () {
    Application::factory()->create([
        'uuid' => (string) Str::uuid(),
        'name' => 'Conflicting App',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'fqdn' => 'https://second-compose.example.com',
        'build_pack' => 'nixpacks',
    ]);

    $this->application->update([
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'docker_compose_domains' => json_encode([
            'web' => [
                'domain' => 'https://first-compose.example.com,https://second-compose.example.com',
                'redirect' => 'both',
            ],
        ]),
    ]);

    $result = checkDomainUsage(resource: $this->application->fresh());

    expect($result['hasConflicts'])->toBeTrue()
        ->and($result['conflicts'])->toHaveCount(1)
        ->and($result['conflicts'][0]['domain'])->toBe('https://second-compose.example.com');
});

it('uses docker compose domains in API conflict checks', function () {
    $composeApplication = Application::factory()->create([
        'uuid' => (string) Str::uuid(),
        'name' => 'Compose API Conflict App',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'fqdn' => null,
        'build_pack' => 'dockercompose',
        'docker_compose_domains' => json_encode([
            'api' => ['domain' => 'https://compose-api.example.com', 'redirect' => 'both'],
        ]),
    ]);

    $result = checkIfDomainIsAlreadyUsedViaAPI(
        ['https://compose-api.example.com'],
        (string) $this->team->id,
        $this->application->uuid,
    );

    expect($result['hasConflicts'])->toBeTrue()
        ->and($result['conflicts'])->toHaveCount(1)
        ->and($result['conflicts'][0]['resource_uuid'])->toBe($composeApplication->uuid)
        ->and($result['conflicts'][0]['service_name'])->toBe('api');
});

it('saves after confirming a domain conflict on edit', function () {
    Application::factory()->create([
        'uuid' => (string) Str::uuid(),
        'name' => 'Edit Conflict App',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'fqdn' => 'https://taken.example.com',
        'build_pack' => 'nixpacks',
    ]);

    $this->application->update(['fqdn' => 'https://original.example.com']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 0)
        ->set('editingDomainParts.scheme', 'https')
        ->set('editingDomainParts.host', 'taken.example.com')
        ->call('updateDomain')
        ->assertSet('showDomainConflictModal', true)
        ->assertSet('pendingAction', 'update')
        ->call('confirmDomainUsage')
        ->assertSet('showDomainConflictModal', false)
        ->assertSet('pendingAction', null)
        ->assertDispatched('success');

    expect($this->application->fresh()->fqdn)->toBe('https://taken.example.com');
});

it('clears pending conflict action when the conflict modal is dismissed', function () {
    Application::factory()->create([
        'uuid' => (string) Str::uuid(),
        'name' => 'Dismiss Conflict App',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'fqdn' => 'https://dismiss.example.com',
        'build_pack' => 'nixpacks',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomain', 'https://dismiss.example.com')
        ->call('addDomain')
        ->assertSet('showDomainConflictModal', true)
        ->assertSet('pendingAction', 'add')
        ->set('showDomainConflictModal', false)
        ->assertSet('pendingAction', null)
        ->assertSet('forceSaveDomains', false);

    expect($this->application->fresh()->fqdn)->toBeNull();
});

it('does not show a suggested row when both www variants are configured', function () {
    $this->application->update([
        'fqdn' => 'https://example.com,https://www.example.com',
        'redirect' => 'both',
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);

    expect(collect($component->get('domainRows'))->where('is_suggested', true))->toHaveCount(0);
});

it('groups compose domains by service and hides empty services', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://web.example.com'],
            'api' => ['domain' => null],
        ]),
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);
    // parse() may not yield services in tests; force the compose service list used for grouping.
    $component->set('isCompose', true);
    $component->set('composeServices', ['web', 'api']);
    $component->instance()->domainRows = (function () use ($component) {
        $method = new ReflectionMethod($component->instance(), 'buildDomainRows');

        return $method->invoke($component->instance());
    })();

    $component
        ->assertSee('web')
        ->assertSee('https://web.example.com')
        ->assertDontSee('No domains for this service');
});

it('uses the dns badge as progress for single and all application checks', function (string $action, array $parameters) {
    Queue::fake();
    $this->application->update(['fqdn' => 'https://badge.example.com']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call($action, ...$parameters)
        ->assertSet('domainRows.0.dns_status', 'checking')
        ->assertSee('Checking DNS...');

    Queue::assertPushed(CheckDomainDnsJob::class, 1);
})->with([
    'single domain' => ['checkDomainDns', [0]],
    'all domains' => ['checkAllDns', []],
]);

it('keeps domain settings as a draft until the modal is saved', function () {
    $this->application->update([
        'fqdn' => 'https://app.example.com',
        'redirect' => 'both',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 0)
        ->set('editingIndexing', 'noindex')
        ->set('editingRedirect', 'www');

    expect($this->application->fresh()->redirect)->toBe('both')
        ->and($this->application->noindexDomains()->all())->toBe([]);
});

it('saves all domain modal settings together', function () {
    Queue::fake();
    $this->application->update([
        'fqdn' => 'https://app.example.com',
        'redirect' => 'both',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 0)
        ->set('editingIndexing', 'noindex')
        ->set('editingRedirect', 'www')
        ->call('updateDomain')
        ->assertHasNoErrors()
        ->assertDispatched('success');

    $application = $this->application->fresh();

    expect($application->redirect)->toBe('www')
        ->and($application->noindexDomains()->all())->toBe(['https://app.example.com'])
        ->and(explode(',', $application->fqdn))->toContain('https://www.app.example.com');
    Queue::assertPushed(CheckDomainDnsJob::class, 1);
    Queue::assertPushed(CheckDomainDnsJob::class, fn (CheckDomainDnsJob $job): bool => $job->url === 'https://www.app.example.com');
});

it('regenerates an application domain as a draft while preserving its url settings', function () {
    $this->server->settings()->update(['wildcard_domain' => 'https://wildcard.example.net']);
    $this->application->update(['fqdn' => 'http://old.example.com:8080/api']);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 0)
        ->call('regenerateEditingDomain')
        ->assertSet('editingDomainParts.scheme', 'http')
        ->assertSet('editingDomainParts.port', '8080')
        ->assertSet('editingDomainParts.path', '/api');

    expect($component->get('editingDomainParts')['host'])
        ->toEndWith('.wildcard.example.net')
        ->not->toBe('old.example.com')
        ->and($this->application->fresh()->fqdn)->toBe('http://old.example.com/api')
        ->and($this->application->fresh()->domain_port_overrides)->toMatchArray([
            'http://old.example.com/api' => 8080,
        ]);
});

it('starts a dns check after a manually edited application domain is saved', function () {
    Queue::fake();
    $settings = InstanceSettings::get();
    $settings->is_dns_validation_enabled = true;
    $settings->save();
    $this->application->update(['fqdn' => 'https://old.example.com:81']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 0)
        ->assertSet('editingDomainParts.port', '81')
        ->set('editingDomainParts.host', 'manual.example.com')
        ->call('updateDomain')
        ->assertSet('domainRows', fn (array $rows): bool => collect($rows)->contains(
            fn (array $row): bool => $row['url'] === 'https://manual.example.com' && $row['dns_status'] === 'checking'
        ));

    expect($this->application->fresh()->domain_dns_statuses['https://manual.example.com']['status'] ?? null)->toBe('checking');
    Queue::assertPushed(CheckDomainDnsJob::class, fn (CheckDomainDnsJob $job): bool => $job->url === 'https://manual.example.com'
        && $job->statusKey === 'https://manual.example.com');
});

it('does not start a dns check when only application domain settings change', function () {
    Queue::fake();
    $this->application->update(['fqdn' => 'https://unchanged.example.com']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 0)
        ->set('editingIndexing', 'noindex')
        ->call('updateDomain')
        ->assertHasNoErrors();

    Queue::assertNotPushed(CheckDomainDnsJob::class);
});

it('starts a dns check when the application domain scheme changes', function () {
    Queue::fake();
    $this->application->update(['fqdn' => 'http://scheme.example.com']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 0)
        ->set('editingDomainParts.scheme', 'https')
        ->call('updateDomain')
        ->assertHasNoErrors();

    Queue::assertPushed(CheckDomainDnsJob::class, fn (CheckDomainDnsJob $job): bool => $job->url === 'https://scheme.example.com');
});

it('does not start a dns check when only the internal port changes', function () {
    Queue::fake();
    $this->application->update([
        'fqdn' => 'https://port.example.com:81',
        'ports_exposes' => '81,82',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 0)
        ->set('editingDomainParts.port', '82')
        ->call('updateDomain')
        ->assertHasNoErrors();

    Queue::assertNotPushed(CheckDomainDnsJob::class);
});

it('regenerates configured www pairs together and preserves each url settings', function () {
    $this->server->settings()->update(['wildcard_domain' => 'https://wildcard.example.net']);
    $this->application->update([
        'fqdn' => 'http://app.example.com:8080/api,https://www.app.example.com:9090/admin',
        'redirect' => 'www',
        'noindex_domains' => ['https://www.app.example.com/admin'],
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 0)
        ->call('regenerateEditingDomain');

    $generatedHost = $component->get('editingDomainParts')['host'];

    $component->call('updateDomain')->assertHasNoErrors();

    $application = $this->application->fresh();
    expect(explode(',', $application->fqdn))->toBe([
        "http://{$generatedHost}/api",
        "https://www.{$generatedHost}/admin",
    ])->and($application->noindexDomains()->all())->toBe([
        "https://www.{$generatedHost}/admin",
    ])->and($application->domain_port_overrides)->toMatchArray([
        "http://{$generatedHost}/api" => 8080,
        "https://www.{$generatedHost}/admin" => 9090,
    ]);
});

it('does not create a missing redirect counterpart while regenerating one domain', function () {
    $this->application->update([
        'fqdn' => 'https://app.example.com',
        'redirect' => 'www',
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 0)
        ->call('regenerateEditingDomain');

    $generatedHost = $component->get('editingDomainParts')['host'];
    $component->call('updateDomain')->assertHasNoErrors();

    expect($this->application->fresh()->fqdn)->toBe("https://{$generatedHost}");
});

it('saves regenerated compose domain drafts for only the selected service', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n  api:\n    image: nginx:alpine\n",
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://web.example.com/api', 'redirect' => 'both'],
            'api' => ['domain' => 'https://api.example.com', 'redirect' => 'both'],
        ]),
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);
    $webIndex = collect($component->get('domainRows'))->search(
        fn (array $row): bool => ($row['service'] ?? null) === 'web' && ! ($row['is_suggested'] ?? false)
    );

    $component
        ->call('startEdit', $webIndex)
        ->set('editingIndexing', 'noindex')
        ->set('editingRedirect', 'www')
        ->call('regenerateEditingDomain');

    $generatedHost = $component->get('editingDomainParts')['host'];

    $component->call('updateDomain')->assertHasNoErrors();

    $application = $this->application->fresh();
    $domains = json_decode($application->docker_compose_domains, true);

    expect($domains['web']['domain'])->toBe("https://{$generatedHost}/api,https://www.{$generatedHost}/api")
        ->and($domains['web']['redirect'])->toBe('www')
        ->and($domains['api'])->toMatchArray(['domain' => 'https://api.example.com', 'redirect' => 'both'])
        ->and($application->noindexDomains()->all())->toBe(["https://{$generatedHost}/api"]);
});

it('updates a compose service redirect from the domains table', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n",
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://web.example.com', 'redirect' => 'both'],
        ]),
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('isCompose', true)
        ->set('composeServices', ['web'])
        ->call('updateServiceRedirect', 'web', 'www')
        ->assertDispatched('success');

    $domains = json_decode($this->application->fresh()->docker_compose_domains, true);

    expect(data_get($domains, 'web.redirect'))->toBe('www')
        ->and(data_get($domains, 'web.domain'))->toContain('https://www.web.example.com');
});

it('exposes the domains route in the application configuration menu', function () {
    $url = route('project.application.domains', [
        'project_uuid' => $this->project->uuid,
        'environment_uuid' => $this->environment->uuid,
        'application_uuid' => $this->application->uuid,
    ]);

    $this->get($url)
        ->assertSuccessful()
        ->assertSeeLivewire(Domains::class)
        ->assertSee('Domains');
});

it('sets redirect direction per compose service without changing other services', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n  api:\n    image: node:alpine\n",
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://web.example.com', 'redirect' => 'both'],
            'api' => ['domain' => 'https://api.example.com,https://www.api.example.com', 'redirect' => 'both'],
        ]),
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('isCompose', true)
        ->set('composeServices', ['web', 'api'])
        ->set('serviceRedirects.web', 'www')
        ->call('setServiceRedirect', 'web')
        ->assertDispatched('success');

    $this->application->refresh();
    $domains = json_decode($this->application->docker_compose_domains, true);

    expect(data_get($domains, 'web.redirect'))->toBe('www')
        ->and(data_get($domains, 'web.domain'))->toContain('https://www.web.example.com')
        ->and(data_get($domains, 'api.redirect'))->toBe('both')
        ->and(data_get($domains, 'api.domain'))->toBe('https://api.example.com,https://www.api.example.com');
});

it('auto-adds missing www pair for a single compose service redirect', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n",
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://web.example.com', 'redirect' => 'both'],
        ]),
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('isCompose', true)
        ->set('composeServices', ['web'])
        ->set('serviceRedirects.web', 'www')
        ->call('setServiceRedirect', 'web')
        ->assertDispatched('success');

    $this->application->refresh();
    $domains = json_decode($this->application->docker_compose_domains, true);
    $webDomains = explode(',', (string) data_get($domains, 'web.domain'));

    expect(data_get($domains, 'web.redirect'))->toBe('www')
        ->and($webDomains)->toContain('https://web.example.com')
        ->and($webDomains)->toContain('https://www.web.example.com');
});

it('saves domain port overrides separately from the public FQDN', function () {
    $this->application->update([
        'fqdn' => 'https://one.example.com:3000,https://two.example.com:8080',
    ]);

    $this->application->refresh();

    expect($this->application->fqdn)
        ->toBe('https://one.example.com,https://two.example.com')
        ->and($this->application->domain_port_overrides)
        ->toBe([
            'https://one.example.com' => 3000,
            'https://two.example.com' => 8080,
        ]);
});

it('retains an existing domain port override when saving a portless domain', function () {
    $this->application->update([
        'fqdn' => 'https://one.example.com:3000',
    ]);

    $this->application->update([
        'fqdn' => 'https://one.example.com',
    ]);

    expect($this->application->fresh()->fqdn)
        ->toBe('https://one.example.com')
        ->and($this->application->fresh()->domain_port_overrides)
        ->toBe(['https://one.example.com' => 3000]);
});

it('prunes a domain port override when that domain is removed', function () {
    $this->application->update([
        'fqdn' => 'https://one.example.com:3000,https://two.example.com:8080',
    ]);

    $this->application->update([
        'fqdn' => 'https://two.example.com',
    ]);

    expect($this->application->fresh()->fqdn)
        ->toBe('https://two.example.com')
        ->and($this->application->fresh()->domain_port_overrides)
        ->toBe(['https://two.example.com' => 8080]);
});

it('keeps a legacy port-bearing application domain after refresh and reparse', function () {
    $this->application->update([
        'fqdn' => 'https://legacy.example.com',
    ]);

    DB::table('applications')->where('id', $this->application->id)->update([
        'fqdn' => 'https://legacy.example.com:9090',
    ]);

    $application = Application::find($this->application->id);
    $application->refresh();

    expect($application->fqdn)->toBe('https://legacy.example.com:9090');

    applicationParser($application);
    $application->update(['description' => 'unrelated reparse']);

    expect($application->fresh()->fqdn)->toBe('https://legacy.example.com:9090');
});

it('updates search engine indexing from the domains view', function () {
    $this->application->update(['fqdn' => 'https://app.example.com,https://staging.example.com']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 0)
        ->set('editingIndexing', 'noindex')
        ->call('updateDomain')
        ->assertDispatched('configurationChanged')
        ->assertDispatched('success');

    expect($this->application->refresh()->noindexDomains()->all())
        ->toBe(['https://app.example.com']);
});

it('updates search engine indexing for a git docker compose domain', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://compose.example.com'],
        ]),
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('toggleNoindexDomain', 'https://compose.example.com', 'noindex')
        ->assertDispatched('configurationChanged')
        ->assertDispatched('success');

    expect($this->application->refresh()->noindexDomains()->all())
        ->toBe(['https://compose.example.com']);

    $component->call('toggleNoindexDomain', 'https://compose.example.com', 'index');

    expect($this->application->refresh()->noindexDomains()->all())->toBe([]);
});

it('keeps noindex domains when normalizing a custom domain port', function () {
    $this->application->update([
        'fqdn' => 'https://staging.example.com:8080',
        'noindex_domains' => ['https://staging.example.com:8080'],
    ]);

    expect($this->application->refresh())
        ->fqdn->toBe('https://staging.example.com')
        ->noindex_domains->toBe(['https://staging.example.com'])
        ->and($this->application->domain_port_overrides)
        ->toBe(['https://staging.example.com' => 8080]);
});

it('saves a port override from the segmented add-domain form', function () {
    $this->application->update(['ports_exposes' => '3000,8080']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomainParts.host', 'example.com')
        ->set('newDomainParts.port', '8080')
        ->call('addDomain')
        ->assertHasNoErrors()
        ->assertDispatched('success')
        ->assertSee('Internal port 8080')
        ->assertDontSee('https://example.com:8080');

    $this->application->refresh();

    expect(explode(',', (string) $this->application->fqdn))
        ->toContain('https://example.com')
        ->not->toContain('https://example.com:8080')
        ->and($this->application->domain_port_overrides['https://example.com'] ?? null)
        ->toBe(8080);
});

it('rejects adding a domain whose portless URL is already configured', function () {
    $this->application->update([
        'fqdn' => 'https://example.com:3000',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomainParts.host', 'example.com')
        ->set('newDomainParts.port', '8080')
        ->call('addDomain')
        ->assertHasErrors('newDomain');

    expect($this->application->fresh()->fqdn)->toBe('https://example.com')
        ->and($this->application->fresh()->domain_port_overrides)
        ->toBe(['https://example.com' => 3000]);
});

it('rejects renaming a domain to a port variant of another configured domain', function () {
    $this->application->update([
        'fqdn' => 'https://first.example.com:3000,https://second.example.com:4000',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 1)
        ->set('editingDomainParts.host', 'first.example.com')
        ->set('editingDomainParts.port', '8080')
        ->call('updateDomain')
        ->assertHasErrors('editingDomain');

    expect($this->application->fresh()->fqdn)
        ->toBe('https://first.example.com,https://second.example.com')
        ->and($this->application->fresh()->domain_port_overrides)
        ->toBe([
            'https://first.example.com' => 3000,
            'https://second.example.com' => 4000,
        ]);
});

it('composes segmented add-domain fields into a port override when the changed flag is false', function () {
    $this->application->update(['ports_exposes' => '3000,8080']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomainParts.host', 'example.com')
        ->set('newDomainParts.port', '8080')
        ->set('newDomainPartsChanged', false)
        ->call('addDomain')
        ->assertHasNoErrors()
        ->assertDispatched('success');

    expect($this->application->fresh()->fqdn)
        ->toContain('https://example.com')
        ->not->toContain(':8080')
        ->and($this->application->fresh()->domain_port_overrides)
        ->toHaveKey('https://example.com', 8080);
});

it('retains different port overrides for two application domains', function () {
    $this->application->update(['ports_exposes' => '3000,8080']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomainParts.host', 'one.example.com')
        ->set('newDomainParts.port', '3000')
        ->call('addDomain')
        ->assertHasNoErrors()
        ->set('newDomainParts.host', 'two.example.com')
        ->set('newDomainParts.port', '8080')
        ->call('addDomain')
        ->assertHasNoErrors();

    $this->application->refresh();

    expect($this->application->domain_port_overrides['https://one.example.com'] ?? null)->toBe(3000)
        ->and($this->application->domain_port_overrides['https://two.example.com'] ?? null)->toBe(8080)
        ->and(explode(',', (string) $this->application->fqdn))
        ->toContain('https://one.example.com')
        ->toContain('https://two.example.com')
        ->not->toContain('https://one.example.com:3000')
        ->not->toContain('https://two.example.com:8080');
});

it('reopens edit with the saved domain port override', function () {
    $this->application->update([
        'ports_exposes' => '3000,8080',
        'fqdn' => 'https://example.com:8080',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSet('domainRows.0.url', 'https://example.com')
        ->assertSet('domainRows.0.internal_port', 8080)
        ->assertSet('domainRows.0.has_port_override', true)
        ->call('startEdit', 0)
        ->assertSet('editingDomainParts.port', '8080')
        ->assertSet('editingDomainParts.host', 'example.com');
});

it('does not prefill the default internal port when editing a domain without a port override', function () {
    $this->application->update([
        'ports_exposes' => '3000,8080',
        'fqdn' => 'https://example.com',
        'domain_port_overrides' => null,
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSet('domainRows.0.internal_port', 3000)
        ->assertSet('domainRows.0.has_port_override', false)
        ->call('startEdit', 0)
        ->assertSet('editingDomainParts.port', '');
});

it('passes the inherited internal port to the domain settings modal', function () {
    $this->application->update([
        'ports_exposes' => '3000,8080',
        'fqdn' => 'https://example.com:8080',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSet('domainRows.0.internal_port', 8080)
        ->assertSet('domainRows.0.inherited_port', 3000)
        ->call('startEdit', 0)
        ->assertSet('editingInheritedPort', 3000)
        ->call('cancelEdit')
        ->assertSet('editingInheritedPort', null);
});

it('clears a domain port override and shows the default internal port', function () {
    $this->application->update([
        'ports_exposes' => '3000,8080',
        'fqdn' => 'https://one.example.com:8080,https://two.example.com:9090',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSee('Internal port 8080')
        ->call('startEdit', 0)
        ->assertSet('editingDomainParts.port', '8080')
        ->set('editingDomainParts.port', '')
        ->call('updateDomain')
        ->assertHasNoErrors()
        ->assertSee('Internal port 3000')
        ->assertSee('Internal port 9090')
        ->assertDontSee('Internal port 8080');

    $this->application->refresh();

    expect($this->application->fqdn)
        ->toContain('https://one.example.com')
        ->and($this->application->domain_port_overrides)
        ->not->toHaveKey('https://one.example.com')
        ->toHaveKey('https://two.example.com', 9090);
});

it('prunes a domain port override when removing the domain from the ui', function () {
    $this->application->update([
        'ports_exposes' => '3000,8080',
        'fqdn' => 'https://one.example.com:8080,https://two.example.com:3000',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('removeDomain', 0)
        ->assertDispatched('success');

    $this->application->refresh();

    expect($this->application->fqdn)->toBe('https://two.example.com')
        ->and($this->application->domain_port_overrides)
        ->toBe(['https://two.example.com' => 3000]);
});

it('renders a portless domain link with an internal port badge for overrides', function () {
    $this->application->update([
        'ports_exposes' => '3000,8080',
        'fqdn' => 'https://example.com:8080',
    ]);

    $html = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSee('Internal port 8080')
        ->assertSee('https://example.com')
        ->assertDontSee('https://example.com:8080')
        ->html();

    expect($html)
        ->toContain('href="'.getFqdnWithoutPort('https://example.com').'"')
        ->not->toContain('href="https://example.com:8080"');
});

it('shows a warning when a domain has no internal port and ports exposes is empty', function () {
    $this->application->update([
        'ports_exposes' => null,
        'fqdn' => 'https://example.com',
        'domain_port_overrides' => null,
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSet('domainRows.0.internal_port', null)
        ->assertSee('No internal port')
        ->assertDontSee('Internal port ');
});

it('keeps the internal port badge when a domain override exists without ports exposes', function () {
    $this->application->update([
        'ports_exposes' => null,
        'fqdn' => 'https://example.com',
        'domain_port_overrides' => [
            'https://example.com' => 8080,
        ],
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSee('Internal port 8080')
        ->assertDontSee('No internal port');
});

it('distinguishes an inherited internal port from a domain port override', function () {
    $this->application->update([
        'ports_exposes' => '3000,8080',
        'fqdn' => 'https://example.com',
        'domain_port_overrides' => null,
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSee('Internal port 3000')
        ->assertSee('Inherited from the application or Compose service port', false)
        ->assertDontSee('Custom internal port for this domain', false);
});

it('shows the detected compose service port as the inherited internal port', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'ports_exposes' => '3000',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n    expose:\n      - '8069'\n",
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://example.com'],
        ]),
        'fqdn' => null,
        'domain_port_overrides' => null,
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSet('domainRows.0.internal_port', 8069)
        ->assertSet('domainRows.0.has_port_override', false)
        ->assertSee('Internal port 8069')
        ->assertDontSee('Internal port 3000');
});

it('does not show an application port as the inherited port for a compose service without a declared port', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'ports_exposes' => '3000',
        'docker_compose_raw' => "services:\n  backend:\n    build: ./backend\n  frontend:\n    build: ./frontend\n",
        'docker_compose_domains' => json_encode([
            'backend' => ['domain' => 'https://api.example.com'],
            'frontend' => ['domain' => 'https://app.example.com'],
        ]),
        'fqdn' => null,
        'domain_port_overrides' => null,
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSet('domainRows.0.internal_port', null)
        ->assertSet('domainRows.1.internal_port', null)
        ->assertDontSee('Internal port 3000');
});

it('shows the detected compose service port for preview domains', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'ports_exposes' => '3000',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n    ports:\n      - '18069:8069'\n",
    ]);

    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 8069,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/8069',
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://preview.example.com'],
        ]),
    ]);

    Livewire::test(PreviewDomains::class, ['preview' => $preview])
        ->assertSet('domainRows.0.internal_port', 8069)
        ->assertSet('domainRows.0.has_port_override', false)
        ->assertSee('Internal port 8069')
        ->assertDontSee('Internal port 3000');
});

it('does not show an application port for a preview compose service without a declared port', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'ports_exposes' => '3000',
        'docker_compose_raw' => "services:\n  backend:\n    build: ./backend\n  frontend:\n    build: ./frontend\n",
    ]);

    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 8070,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/8070',
        'docker_compose_domains' => json_encode([
            'frontend' => ['domain' => 'https://preview.example.com'],
        ]),
    ]);

    Livewire::test(PreviewDomains::class, ['preview' => $preview])
        ->assertSet('domainRows.0.internal_port', null)
        ->assertDontSee('Internal port 3000');
});

it('keeps a legacy port-bearing url port in the edit field as an internal port override', function () {
    $this->application->update([
        'ports_exposes' => '3000,8080',
        'fqdn' => 'https://legacy.example.com',
    ]);

    DB::table('applications')->where('id', $this->application->id)->update([
        'fqdn' => 'https://legacy.example.com:9090',
        'domain_port_overrides' => null,
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->assertSet('domainRows.0.url', 'https://legacy.example.com:9090')
        ->assertSet('domainRows.0.internal_port', 9090)
        ->assertSet('domainRows.0.has_port_override', true)
        ->assertSee('Internal port 9090')
        ->call('startEdit', 0)
        ->assertSet('editingDomainParts.port', '9090');
});

it('stores compose domain port overrides without wiping other services', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'ports_exposes' => '3000,8080',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n    expose: [8080]\n  api:\n    image: node:alpine\n",
        'docker_compose_domains' => json_encode([
            'api' => ['domain' => 'https://api.example.com', 'redirect' => 'both'],
        ]),
        'domain_port_overrides' => [
            'https://api.example.com' => 4000,
        ],
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomainService', 'web')
        ->set('newDomainParts.host', 'web.example.com')
        ->set('newDomainParts.port', '8080')
        ->set('newDomainPartsChanged', false)
        ->call('addDomain')
        ->assertHasNoErrors()
        ->assertSee('Internal port 8080');

    $this->application->refresh();
    $domains = json_decode($this->application->docker_compose_domains, true);

    expect(data_get($domains, 'web.domain'))
        ->toContain('https://web.example.com')
        ->not->toContain(':8080')
        ->and($this->application->fqdn)->toBeNull()
        ->and($this->application->domain_port_overrides)
        ->toHaveKey('https://web.example.com', 8080)
        ->toHaveKey('https://api.example.com', 4000);
});

it('saves an unrecognized compose domain port after confirming the warning', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'ports_exposes' => '3000',
        'docker_compose_raw' => "services:\n  frontend:\n    build: ./frontend\n",
        'docker_compose_domains' => json_encode([
            'frontend' => ['domain' => 'https://app.example.com'],
        ]),
        'domain_port_overrides' => null,
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 0)
        ->set('editingDomainParts.port', '80')
        ->call('updateDomain')
        ->assertSet('showPortWarningModal', true)
        ->call('confirmUseUnknownPort')
        ->assertSet('showPortWarningModal', false)
        ->assertDispatched('success');

    expect($this->application->fresh()->domain_port_overrides)
        ->toBe(['https://app.example.com' => 80]);
});

it('prunes a compose domain port override when that domain is removed', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'ports_exposes' => '3000,8080',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n  api:\n    image: node:alpine\n",
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://web.example.com', 'redirect' => 'both'],
            'api' => ['domain' => 'https://api.example.com', 'redirect' => 'both'],
        ]),
        'domain_port_overrides' => [
            'https://web.example.com' => 8080,
            'https://api.example.com' => 4000,
        ],
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('removeDomain', 0)
        ->assertDispatched('success');

    $this->application->refresh();

    expect($this->application->domain_port_overrides)
        ->not->toHaveKey('https://web.example.com')
        ->toHaveKey('https://api.example.com', 4000)
        ->and($this->application->fqdn)->toBeNull();
});

function applicationDomainPortOverrideApiToken(User $user, Team $team): string
{
    $plainTextToken = Str::random(40);
    $token = $user->tokens()->create([
        'name' => 'application-domain-port-override-api',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => ['*'],
        'team_id' => $team->id,
    ]);
    auth()->logout();

    return $token->getKey().'|'.$plainTextToken;
}

it('application domain port override API update containing a port persists a portless FQDN and override', function () {
    $bearer = applicationDomainPortOverrideApiToken($this->user, $this->team);

    $this->withToken($bearer)
        ->patchJson("/api/v1/applications/{$this->application->uuid}", [
            'domains' => 'https://example.com:8080',
        ])
        ->assertOk();

    $application = $this->application->fresh();

    expect($application->fqdn)->toBe('https://example.com')
        ->and($application->domain_port_overrides)
        ->toBe(['https://example.com' => 8080]);
});

it('application domain port override API update omitting ports preserves overrides for unchanged domains', function () {
    $this->application->update([
        'fqdn' => 'https://one.example.com:3000,https://two.example.com:8080',
    ]);

    $bearer = applicationDomainPortOverrideApiToken($this->user, $this->team);

    $this->withToken($bearer)
        ->patchJson("/api/v1/applications/{$this->application->uuid}", [
            'domains' => 'https://one.example.com,https://two.example.com',
        ])
        ->assertOk();

    $application = $this->application->fresh();

    expect($application->fqdn)->toBe('https://one.example.com,https://two.example.com')
        ->and($application->domain_port_overrides)
        ->toBe([
            'https://one.example.com' => 3000,
            'https://two.example.com' => 8080,
        ]);
});

it('application domain port override API domain removal prunes the override', function () {
    $this->application->update([
        'fqdn' => 'https://one.example.com:3000,https://two.example.com:8080',
    ]);

    $bearer = applicationDomainPortOverrideApiToken($this->user, $this->team);

    $this->withToken($bearer)
        ->patchJson("/api/v1/applications/{$this->application->uuid}", [
            'domains' => 'https://two.example.com',
        ])
        ->assertOk();

    $application = $this->application->fresh();

    expect($application->fqdn)->toBe('https://two.example.com')
        ->and($application->domain_port_overrides)
        ->toBe(['https://two.example.com' => 8080]);
});

it('application domain port override API update of an unrelated field does not rewrite a legacy FQDN', function () {
    $this->application->update([
        'fqdn' => 'https://legacy.example.com',
        'description' => 'before',
    ]);

    DB::table('applications')->where('id', $this->application->id)->update([
        'fqdn' => 'https://legacy.example.com:9090',
    ]);

    $bearer = applicationDomainPortOverrideApiToken($this->user, $this->team);

    $this->withToken($bearer)
        ->getJson("/api/v1/applications/{$this->application->uuid}")
        ->assertOk();

    expect($this->application->fresh()->fqdn)->toBe('https://legacy.example.com:9090');

    $this->withToken($bearer)
        ->patchJson("/api/v1/applications/{$this->application->uuid}", [
            'description' => 'unrelated',
        ])
        ->assertOk();

    $application = $this->application->fresh();

    expect($application->fqdn)->toBe('https://legacy.example.com:9090')
        ->and($application->description)->toBe('unrelated')
        ->and($application->domain_port_overrides)->toBeNull();
});

it('treats ports exposes and existing domain ports as available internal ports', function () {
    $this->application->update([
        'ports_exposes' => '3000,8080',
        'fqdn' => 'https://one.example.com:9090',
    ]);

    $application = $this->application->fresh();

    expect($application->availableInternalPorts())->toBe([3000, 8080, 9090])
        ->and($application->portRequiresConfirmation(3000))->toBeFalse()
        ->and($application->portRequiresConfirmation(8080))->toBeFalse()
        ->and($application->portRequiresConfirmation(9090))->toBeFalse()
        ->and($application->portRequiresConfirmation(5555))->toBeTrue()
        ->and($application->portRequiresConfirmation(null))->toBeFalse();
});

it('shows a port warning when an application domain uses a port that is not exposed or already used', function () {
    $this->application->update(['ports_exposes' => '3000,8080']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomainParts.host', 'example.com')
        ->set('newDomainParts.port', '5555')
        ->call('addDomain')
        ->assertSet('showPortWarningModal', true)
        ->assertSet('unrecognizedPort', 5555);

    expect($this->application->fresh()->fqdn)->toBeNull();
});

it('saves an unrecognized application domain port after confirming the warning', function () {
    $this->application->update(['ports_exposes' => '3000,8080']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('newDomainParts.host', 'example.com')
        ->set('newDomainParts.port', '5555')
        ->call('addDomain')
        ->assertSet('showPortWarningModal', true)
        ->call('confirmUseUnknownPort')
        ->assertSet('showPortWarningModal', false)
        ->assertDispatched('success');

    $application = $this->application->fresh();

    expect(explode(',', (string) $application->fqdn))
        ->toContain('https://example.com')
        ->and($application->domain_port_overrides['https://example.com'] ?? null)->toBe(5555);
});

it('does not warn when editing an application domain to a port already used by another domain', function () {
    $this->application->update([
        'ports_exposes' => '3000',
        'fqdn' => 'https://one.example.com:9090,https://two.example.com',
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 1)
        ->set('editingDomainParts.port', '9090')
        ->call('updateDomain')
        ->assertSet('showPortWarningModal', false)
        ->assertDispatched('success');
});

it('does not inherit the application port for single-service compose domains', function (string $extraService, bool $isPreview, bool $isStatic) {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'ports_exposes' => '3000',
        'docker_compose_raw' => "services:\n  web:\n    image: httpd:2.4-alpine\n".$extraService,
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://apache.example.com'],
        ]),
        'fqdn' => null,
        'domain_port_overrides' => null,
    ]);

    $this->application->settings()->update(['is_static' => $isStatic]);

    if ($isPreview) {
        $preview = ApplicationPreview::create([
            'application_id' => $this->application->id,
            'pull_request_id' => 1,
            'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/1',
            'docker_compose_domains' => $this->application->docker_compose_domains,
        ]);
        $component = Livewire::test(PreviewDomains::class, ['preview' => $preview]);
    } else {
        $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);
    }

    $component->assertSet('domainRows.0.internal_port', null)
        ->assertSet('domainRows.0.has_port_override', false)
        ->assertDontSee('Internal port 3000');
})->with([
    'web only' => '',
    'web and database' => "  database:\n    image: postgres:16-alpine\n",
])->with([false, true])->with([false, true]);

it('checks compose ports against the selected service when saving domains', function (string $action, int $port, bool $warn) {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'ports_exposes' => '3000',
        'docker_compose_raw' => <<<'YAML'
services:
  web:
    image: nginx:alpine
    expose:
      - 8080
      - 8081
    ports:
      - target: 8082
        published: 18082
      - "18083:8083"
  api:
    image: nginx:alpine
    expose:
      - 9090
YAML,
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://existing.example.com'],
            'api' => ['domain' => 'https://api.example.com:9090'],
        ]),
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);
    if ($action === 'add') {
        $component->set('newDomainService', 'web')
            ->set('newDomainParts.host', 'new.example.com')
            ->set('newDomainParts.port', (string) $port)
            ->call('addDomain');
        $domain = 'https://new.example.com';
    } else {
        $component->call('startEdit', 0)
            ->set('editingDomainParts.port', (string) $port)
            ->call('updateDomain');
        $domain = 'https://existing.example.com';
    }

    $component->assertHasNoErrors()->assertSet('showPortWarningModal', $warn);

    if ($warn) {
        expect($this->application->fresh()->domain_port_overrides ?? [])->not->toHaveKey($domain);
        $component->assertSet('unrecognizedPort', $port)
            ->call('confirmUseUnknownPort')
            ->assertSet('showPortWarningModal', false);
    }

    $component->assertDispatched('success');
    expect($this->application->fresh()->domain_port_overrides[$domain] ?? null)->toBe($port);
})->with(['add', 'edit'])->with([
    'first exposed port' => [8080, false],
    'second exposed port' => [8081, false],
    'long syntax target' => [8082, false],
    'short syntax target' => [8083, false],
    'global port' => [3000, true],
    'another service port' => [9090, true],
    'published host port' => [18082, true],
]);

it('keeps an existing custom compose port without another warning', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'ports_exposes' => '3000',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n    expose: [8080]\n",
        'docker_compose_domains' => json_encode(['web' => ['domain' => 'https://existing.example.com:7070']]),
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 0)
        ->assertSet('editingDomainParts.port', '7070')
        ->call('updateDomain')
        ->assertHasNoErrors()
        ->assertSet('showPortWarningModal', false)
        ->assertDispatched('success');

    expect($this->application->fresh()->domain_port_overrides['https://existing.example.com'] ?? null)->toBe(7070);
});

it('keeps the selected application domain when a refresh reorders dns rows', function (bool $compose) {
    $first = 'https://first.example.com';
    $second = 'https://second.example.com';
    $this->application->update($compose ? [
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n    expose: [80]\n",
        'docker_compose_domains' => json_encode(['web' => ['domain' => "$first,$second"]]),
    ] : ['fqdn' => "$first,$second"]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 0)
        ->set('editingDomainParts.host', 'renamed.example.com');
    $this->application->update(['domain_dns_statuses' => [
        ($compose ? 'web|' : '').$second => ['status' => 'failed', 'message' => 'Mismatch'],
    ]]);

    $component->call('refreshDomains')
        ->assertSet('editingIndex', 1)
        ->assertSet('editingDomainParts.host', 'renamed.example.com')
        ->call('toggleNoindexDomain', $first, 'noindex')
        ->call('updateDomain')
        ->assertHasNoErrors();

    $this->application->refresh();
    $domains = $compose ? json_decode($this->application->docker_compose_domains, true)['web']['domain'] : $this->application->fqdn;
    expect(explode(',', $domains))->toBe(['https://renamed.example.com', $second]);
})->with([false, true]);

it('inherits application counterpart ports without changing configured counterparts', function (bool $compose, ?int $override, string $redirect) {
    $host = $redirect === 'www' ? 'app.example.com' : 'www.app.example.com';
    $counterpart = $redirect === 'www' ? 'www.app.example.com' : 'app.example.com';
    $url = "https://$host/blog";
    $pairedUrl = "https://$counterpart/blog";
    $existing = 'http://existing.example.com,https://www.existing.example.com';
    $this->application->update(array_merge([
        'ports_exposes' => '80',
        'domain_port_overrides' => array_filter([
            $url => $override,
            'https://www.existing.example.com' => 9090,
        ], fn ($port) => $port !== null),
    ], $compose ? [
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n    expose: [80]\n",
        'docker_compose_domains' => json_encode(['web' => ['domain' => "$url,$existing"]]),
    ] : ['fqdn' => "$url,$existing"]));

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);
    if ($compose) {
        $component->call('updateServiceRedirect', 'web', $redirect);
    } else {
        $component->call('updateRedirect', $redirect);
    }
    $component->assertHasNoErrors()->assertSet('showPortWarningModal', false);

    $this->application->refresh();
    $domains = $compose ? json_decode($this->application->docker_compose_domains, true)['web']['domain'] : $this->application->fqdn;
    expect($domains)->toContain($pairedUrl)->toContain($existing)
        ->and($this->application->domain_port_overrides[$pairedUrl] ?? 80)->toBe($override ?? 80)
        ->and($this->application->domain_port_overrides[$url] ?? null)->toBe($override)
        ->and($this->application->domain_port_overrides['https://www.existing.example.com'])->toBe(9090);
})->with([false, true])->with([null, 8080])->with(['www', 'non-www']);

it('preserves pending application redirect through refresh and resolves its domain conflict', function (bool $compose, bool $cancel) {
    Application::factory()->create([
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'fqdn' => 'https://www.pending.example.com',
        'build_pack' => 'nixpacks',
    ]);
    $url = 'https://pending.example.com';
    $this->application->update(array_merge([
        'domain_port_overrides' => [$url => 8080],
    ], $compose ? [
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  web.app:\n    image: nginx:alpine\n    expose: [80]\n",
        'docker_compose_domains' => json_encode([
            'web.app' => ['domain' => $url, 'redirect' => 'both'],
            'occupied' => ['domain' => 'https://www.pending.example.com'],
        ]),
    ] : ['fqdn' => $url]));

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);
    $property = $compose ? 'serviceRedirects.'.str_replace('.', '__dot__', 'web.app') : 'redirect';
    if ($compose) {
        $component->call('updateServiceRedirect', 'web.app', 'www');
    } else {
        $component->call('updateRedirect', 'www');
    }
    $component->assertSet('showDomainConflictModal', true)
        ->call('refreshDomains')
        ->assertSet($property, 'www');

    if ($cancel) {
        $component->set('showDomainConflictModal', false)
            ->assertSet($property, 'both')
            ->assertSet('pendingAction', null)
            ->assertSet('pendingRedirectService', null);
    } else {
        $component->call('confirmDomainUsage')
            ->assertHasNoErrors()
            ->assertSet('pendingAction', null)
            ->assertSet('pendingRedirectService', null)
            ->assertSet($property, 'www');
    }

    $this->application->refresh();
    $storedRedirect = $compose ? json_decode($this->application->docker_compose_domains, true)['web.app']['redirect'] : $this->application->redirect;
    expect($storedRedirect)->toBe($cancel ? 'both' : 'www');
    if (! $cancel) {
        expect($this->application->domain_port_overrides['https://www.pending.example.com'] ?? null)->toBe(8080);
    }
})->with([false, true])->with([false, true]);

it('keeps the selected application domain when removing an earlier row', function () {
    $this->application->update(['fqdn' => 'https://first.example.com,https://second.example.com']);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('startEdit', 1)
        ->call('removeDomain', 0)
        ->assertSet('editingIndex', 0)
        ->set('editingDomainParts.host', 'renamed.example.com')
        ->call('updateDomain')
        ->assertHasNoErrors();

    expect($this->application->fresh()->fqdn)->toBe('https://renamed.example.com');
});

it('prevents members from cancelling protected application redirect conflict state', function () {
    $this->team->members()->updateExistingPivot($this->user->id, ['role' => 'member']);
    $this->actingAs($this->user->fresh());

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->set('showDomainConflictModal', true)
        ->set('showDomainConflictModal', false)
        ->assertForbidden();
});

it('restarts a dns check when the domain already has a completed result', function () {
    Queue::fake();

    $url = 'https://dns-recheck.example.com';
    $this->application->update([
        'fqdn' => $url,
        'domain_dns_statuses' => [
            $url => [
                'status' => 'failed',
                'message' => 'Required DNS record type A pointing to 203.0.113.10',
                'expected_ip' => '203.0.113.10',
                'checked_at' => now()->subDay()->toIso8601String(),
            ],
        ],
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('checkDomainDns', 0)
        ->assertSet('domainRows.0.dns_status', 'checking');

    expect($this->application->fresh()->domain_dns_statuses[$url]['status'])->toBe('checking');

    Queue::assertPushed(CheckDomainDnsJob::class);
});

it('does not overwrite a completed dns result with stale checking state', function () {
    $url = 'https://dns-stale.example.com';
    $this->application->update([
        'fqdn' => $url,
        'domain_dns_statuses' => [
            $url => [
                'status' => 'checking',
                'message' => 'Checking DNS...',
                'check_id' => 'stale-check',
            ],
        ],
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);

    $this->application->update([
        'domain_dns_statuses' => [
            $url => [
                'status' => 'ok',
                'message' => 'DNS looks correct.',
                'check_id' => 'completed-check',
            ],
        ],
    ]);

    $method = new ReflectionMethod($component->instance(), 'persistDomainDnsStatuses');
    $method->invoke($component->instance());

    expect($this->application->fresh()->domain_dns_statuses[$url])
        ->toMatchArray([
            'status' => 'ok',
            'message' => 'DNS looks correct.',
            'check_id' => 'completed-check',
        ]);
});

it('replaces a completed dns result when the domain is checked again', function () {
    $settings = InstanceSettings::get();
    $settings->is_dns_validation_enabled = true;
    $settings->save();

    $url = 'https://this-domain-should-not-resolve-for-coolify-tests.invalid';
    $checkedAt = now()->subDays(12)->toIso8601String();
    $this->application->update([
        'fqdn' => $url,
        'domain_dns_statuses' => [
            $url => [
                'status' => 'ok',
                'message' => 'DNS looks correct.',
                'expected_ip' => '203.0.113.10',
                'checked_at' => $checkedAt,
            ],
        ],
    ]);

    Livewire::test(Domains::class, ['application' => $this->application->fresh()])
        ->call('checkDomainDns', 0)
        ->call('pollDnsChecks')
        ->assertSet('domainRows.0.dns_status', 'failed');

    expect($this->application->fresh()->domain_dns_statuses[$url])
        ->status->toBe('failed')
        ->checked_at->not->toBe($checkedAt);
});

it('restarts a preview dns check when the domain already has a completed result', function () {
    Queue::fake();

    $url = 'https://preview-recheck.example.com';
    $statusKey = hash('sha256', $url.'|');
    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 54,
        'pull_request_html_url' => 'https://github.com/coollabsio/coolify/pull/54',
        'fqdn' => $url,
        'domain_dns_statuses' => [
            $statusKey => [
                'status' => 'failed',
                'message' => 'Required DNS record type A pointing to 203.0.113.10',
            ],
        ],
    ]);

    Livewire::test(PreviewDomains::class, ['preview' => $preview])
        ->call('checkDomainDns', 0)
        ->assertSet('domainRows.0.dns_status', 'checking');

    expect($preview->fresh()->domain_dns_statuses[$statusKey]['status'])->toBe('checking');

    Queue::assertPushed(CheckDomainDnsJob::class);
});

it('shows a manual dns note instead of create buttons when the server has no public ip', function (string $address) {
    $this->server->update(['ip' => $address]);
    Http::fake();

    $component = openDnsProviderModalWithZone($this->team, $this->application)
        ->assertSet('showDnsProviderModal', true)
        ->call('openManualDnsRecords');

    expect($component->html())
        ->toContain('The server has no public IP address; add the DNS record manually.')
        ->not->toContain('Create DNS record')
        ->not->toContain('Add with Cloudflare');
    Http::assertNothingSent();
})->with(['10.0.0.5', '100.100.1.1', 'fd00::5']);

it('offers dns provider record creation for a public server ip', function () {
    $component = openDnsProviderModalWithZone($this->team, $this->application)->call('openManualDnsRecords');

    expect($component->html())
        ->toContain('Create DNS record')
        ->toContain('Add with Cloudflare')
        ->not->toContain('The server has no public IP address; add the DNS record manually.');
});

it('does not parse the compose file or queue file sync jobs when it shows compose application domains', function () {
    Queue::fake();

    $this->application->update([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n    volumes:\n      - web-data:/data\n  api:\n    image: nginx:alpine\n    volumes:\n      - api-data:/data\n      - api-conf:/etc/api\nvolumes:\n  web-data:\n  api-data:\n  api-conf:\n",
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://compose-poll-test.invalid'],
        ]),
        'fqdn' => null,
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);
    $component->call('pollDnsChecks')->call('pollDnsChecks')->call('pollDnsChecks');

    expect(Queue::pushed(ServerFilesFromServerJob::class))->toHaveCount(0)
        ->and($this->application->persistentStorages()->count())->toBe(0)
        ->and($component->get('composeServices'))->toBe(['web', 'api']);
});

it('does not suggest a www counterpart for bare IP hosts', function (string $url) {
    $wwwCounterpartUrl = new ReflectionMethod(Domains::class, 'wwwCounterpartUrl');

    expect($wwwCounterpartUrl->invoke(new Domains, $url))->toBeNull()
        ->and($wwwCounterpartUrl->invoke(new Domains, $url, true))->toBeNull();
})->with([
    'IPv4' => 'http://192.0.2.10:3000',
    'IPv6' => 'http://[2a01:4f8::1]',
    'IPv6 with port' => 'http://[2a01:4f8::1]:8080/app',
]);

it('still suggests a www counterpart for a hostname', function () {
    $wwwCounterpartUrl = new ReflectionMethod(Domains::class, 'wwwCounterpartUrl');

    expect($wwwCounterpartUrl->invoke(new Domains, 'https://example.com:8443/app'))->toBe('https://www.example.com:8443/app');
});

it('lists the hosts of manually managed labels instead of the stored domains', function (string $labels, array $expected) {
    $this->application->update(['fqdn' => 'https://old.example.com', 'custom_labels' => base64_encode($labels)]);
    $this->application->settings()->update(['is_container_label_readonly_enabled' => false]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);

    expect(collect($component->get('domainRows'))->pluck('url')->all())->toBe($expected);
})->with([
    'traefik' => [
        "traefik.enable=true\n"
        ."traefik.http.routers.http-0-app.entryPoints=http\n"
        ."traefik.http.routers.http-0-app.rule=Host(`new.example.com`) && PathPrefix(`/`)\n"
        ."traefik.http.routers.https-0-app.entryPoints=https\n"
        ."traefik.http.routers.https-0-app.rule=Host(`new.example.com`) && PathPrefix(`/`)\n"
        ."traefik.http.routers.https-0-app.tls=true\n"
        .'traefik.http.routers.plain.rule=Host(`a.example.com`) || Host(`b.example.com`)',
        ['https://new.example.com', 'http://a.example.com', 'http://b.example.com'],
    ],
    'caddy' => [
        "caddy_0=https://new.example.com\n"
        ."caddy_0.handle_path=/*\n"
        .'caddy_1=plain.example.com:80',
        ['https://new.example.com', 'http://plain.example.com'],
    ],
    'no readable host' => [
        "traefik.http.routers.app.rule=Host(`\${DOMAIN}`)\n"
        .'traefik.http.routers.regex.rule=HostRegexp(`.+`)',
        ['https://old.example.com'],
    ],
]);

it('lists the stored domains while Coolify manages the labels', function () {
    $this->application->update([
        'fqdn' => 'https://old.example.com',
        'custom_labels' => base64_encode('traefik.http.routers.x.rule=Host(`new.example.com`)'),
    ]);

    $component = Livewire::test(Domains::class, ['application' => $this->application->fresh()]);

    expect(collect($component->get('domainRows'))->pluck('url')->all())->toBe(['https://old.example.com']);
});

function moveApplicationHostToManualLabels(Application $application): Application
{
    $application->update([
        'fqdn' => 'https://old.example.com',
        'custom_labels' => base64_encode("traefik.http.routers.app.rule=Host(`new.example.com`)\ntraefik.http.routers.app.tls=true"),
    ]);
    $application->settings()->update(['is_container_label_readonly_enabled' => false]);

    return $application->fresh();
}

it('checks domain conflicts against the hosts of manually managed labels', function () {
    moveApplicationHostToManualLabels($this->application);

    expect(checkDomainUsage(domain: 'https://new.example.com')['conflicts'])->toHaveCount(1)
        ->and(checkDomainUsage(domain: 'https://old.example.com')['hasConflicts'])->toBeFalse()
        ->and(checkIfDomainIsAlreadyUsedViaAPI(['https://new.example.com'], $this->team->id)['conflicts'])->toHaveCount(1);
});

it('keeps a DNS record in use while manually managed labels route its host', function () {
    $application = moveApplicationHostToManualLabels($this->application);

    expect(app(ManagedDnsRecordCleanup::class)->resourcesUsingHostname('new.example.com')->pluck('uuid')->all())
        ->toBe([$application->uuid]);
});

it('asks before Coolify makes the labels from domains that miss the label hosts', function () {
    $application = moveApplicationHostToManualLabels($this->application);

    $component = Livewire::test(General::class, ['application' => $application])
        ->set('isContainerLabelReadonlyEnabled', true)
        ->call('instantSave')
        ->assertSet('labelHostsLostOnManagedLabels', ['https://new.example.com'])
        ->assertSet('isContainerLabelReadonlyEnabled', false);
    expect($application->fresh()->settings->is_container_label_readonly_enabled)->toBeFalse();

    $component->call('confirmManagedLabels')->assertSet('labelHostsLostOnManagedLabels', []);
    $application = $application->fresh();
    expect($application->settings->is_container_label_readonly_enabled)->toBeTrue()
        ->and(base64_decode($application->custom_labels))->toContain('Host(`old.example.com`)');
});

it('switches to labels managed by Coolify without asking when the domains contain the label hosts', function () {
    $application = moveApplicationHostToManualLabels($this->application);
    $application->update(['fqdn' => 'https://new.example.com']);

    Livewire::test(General::class, ['application' => $application->fresh()])
        ->set('isContainerLabelReadonlyEnabled', true)
        ->call('instantSave')
        ->assertSet('labelHostsLostOnManagedLabels', []);

    expect($application->fresh()->settings->is_container_label_readonly_enabled)->toBeTrue();
});
