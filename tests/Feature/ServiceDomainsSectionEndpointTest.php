<?php

use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia;
use Symfony\Component\Yaml\Yaml;

/*
 * The endpoint select of the Svelte service Domains section (Sections\ServiceDomainsSection) for a Garage service:
 * the endpoints of each application, the endpoint of each domain, and add / update with a selected endpoint.
 */

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Queue::fake();
    config()->set('app.maintenance.store', 'array');
    config()->set('ui.stack', 'svelte');
    InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(['id' => 0], ['is_dns_validation_enabled' => false]));

    $this->user = User::factory()->create();
    $this->team = Team::factory()->create();
    $this->user->teams()->attach($this->team, ['role' => 'owner']);
    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);

    $server = Server::factory()->create(['team_id' => $this->team->id, 'ip' => '203.0.113.10']);
    $server->settings()->update(['wildcard_domain' => 'http://example.com', 'generate_exact_labels' => false]);
    $destination = StandaloneDocker::where('server_id', $server->id)->first()
        ?? StandaloneDocker::factory()->create(['server_id' => $server->id]);
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);

    $this->service = Service::factory()->create([
        'environment_id' => $environment->id,
        'server_id' => $server->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'docker_compose_raw' => Yaml::dump(['services' => ['garage' => [
            'image' => 'dxflrs/garage:v2.5.0',
            'environment' => [
                'GARAGE_S3_API_URL=$GARAGE_S3_API_URL',
                'GARAGE_WEB_URL=$GARAGE_WEB_URL',
                'GARAGE_ADMIN_URL=$GARAGE_ADMIN_URL',
            ],
        ]]]),
    ]);
    $this->garage = ServiceApplication::create([
        'name' => 'garage',
        'service_id' => $this->service->id,
        'image' => 'dxflrs/garage:v2.5.0',
        'fqdn' => 'https://never-routed.example.com',
    ]);
    foreach ([
        'GARAGE_S3_API_URL' => 'https://s3.example.org',
        'GARAGE_WEB_URL' => 'https://web.example.org',
        'GARAGE_ADMIN_URL' => 'https://admin.example.org',
    ] as $key => $value) {
        $this->service->environment_variables()->create(['key' => $key, 'value' => $value]);
    }
    $this->garage->importServiceEndpoints();

    $this->parameters = ['project_uuid' => $project->uuid, 'environment_uuid' => $environment->uuid, 'service_uuid' => $this->service->uuid];
});

it('shows the endpoints of a Garage application and the endpoint of each domain', function () {
    $this->get(route('project.service.domains', $this->parameters))->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page
            ->where('sectionProps.view.serviceApps.0.endpoints', [
                ['value' => 's3', 'label' => 'S3 API (port 3900)'],
                ['value' => 'web', 'label' => 'Website (port 3902)'],
                ['value' => 'admin', 'label' => 'Admin API (port 3903)'],
            ])
            ->where('sectionProps.view.rows', fn ($rows): bool => collect($rows)->firstWhere('url', 'https://web.example.org')['endpointLabel'] === 'Website'
                && collect($rows)->firstWhere('url', 'https://web.example.org')['endpointKey'] === 'web'));
});

it('adds a domain to the selected endpoint', function () {
    $this->postJson(route('project.service.domains.add', $this->parameters), [
        'serviceApplicationId' => $this->garage->id,
        'endpoint' => 'web',
        'parts' => ['scheme' => 'https', 'host' => 'files.example.org', 'port' => '8080', 'path' => ''],
        'partsChanged' => true,
    ])->assertOk();

    $this->garage->refresh();
    expect($this->garage->domain_endpoints['https://files.example.org'])->toBe('web')
        ->and($this->garage->domain_port_overrides['https://files.example.org'])->toBe(3902);
});

it('moves a domain to another endpoint', function () {
    $row = collect($this->get(route('project.service.domains', $this->parameters))->viewData('page')['props']['sectionProps']['view']['rows'])
        ->firstWhere('url', 'https://web.example.org');

    $this->postJson(route('project.service.domains.update', $this->parameters), [
        'domainKey' => $row['domainKey'],
        'endpoint' => 'admin',
        'parts' => $row['editingParts'],
        'partsChanged' => false,
        'indexing' => 'index',
        'redirect' => 'both',
        'originalRedirect' => 'both',
    ])->assertOk();

    $this->garage->refresh();
    expect($this->garage->domain_endpoints['https://web.example.org'])->toBe('admin')
        ->and($this->garage->domain_port_overrides['https://web.example.org'])->toBe(3903);
});
