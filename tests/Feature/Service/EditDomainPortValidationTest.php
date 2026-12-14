<?php

use App\Livewire\Project\Service\Domains;
use App\Livewire\Project\Service\Index;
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
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->withoutVite();
    InstanceSettings::forceCreate(['id' => 0]);

    // Create user and team
    $this->user = User::factory()->create();
    $this->team = Team::factory()->create();
    $this->user->teams()->attach($this->team, ['role' => 'owner']);
    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);

    // Create server
    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
    ]);

    // Create standalone docker destination
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();

    // Create project and environment
    $this->project = Project::factory()->create([
        'team_id' => $this->team->id,
    ]);

    $this->environment = Environment::factory()->create([
        'project_id' => $this->project->id,
    ]);

    // Create service with a name that maps to a template with required port
    $this->service = Service::factory()->create([
        'name' => 'supabase-test123',
        'service_type' => 'supabase',
        'server_id' => $this->server->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'environment_id' => $this->environment->id,
    ]);

    // Create service application
    $this->serviceApplication = ServiceApplication::create([
        'service_id' => $this->service->id,
        'name' => 'web',
        'image' => 'nginx:alpine',
        'fqdn' => 'http://example.com:8000',
    ]);

    // Mock get_service_templates to return a service with required port
    if (! function_exists('get_service_templates_mock')) {
        function get_service_templates_mock()
        {
            return collect([
                'supabase' => [
                    'name' => 'Supabase',
                    'port' => '8000',
                    'documentation' => 'https://supabase.com',
                ],
            ]);
        }
    }
});

it('loads a persisted port override in the service application editor', function () {
    $this->serviceApplication->update([
        'fqdn' => 'https://web.example.com',
        'domain_port_overrides' => [
            'https://web.example.com' => 8080,
        ],
    ]);

    Livewire::test(Index::class, [
        'serviceApplication' => $this->serviceApplication->fresh(),
        'parameters' => [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'service_uuid' => $this->service->uuid,
            'stack_service_uuid' => $this->serviceApplication->uuid,
        ],
        'query' => [],
    ])
        ->assertSet('fqdn', 'https://web.example.com:8080')
        ->assertOk();
});

it('preserves a legacy embedded port when only the description changes', function () {
    ServiceApplication::query()->whereKey($this->serviceApplication->id)->update([
        'fqdn' => 'http://example.com:8080',
        'domain_port_overrides' => null,
    ]);

    Livewire::test(Index::class, [
        'serviceApplication' => $this->serviceApplication->fresh(),
    ])
        ->set('description', 'Updated description')
        ->call('submitApplication')
        ->assertHasNoErrors()
        ->assertSet('showPortWarningModal', false)
        ->assertSet('fqdn', 'http://example.com:8080');

    expect($this->serviceApplication->fresh())
        ->description->toBe('Updated description')
        ->fqdn->toBe('http://example.com')
        ->domain_port_overrides->toBe(['http://example.com' => 8080]);
});

it('prefers a persisted override over a legacy embedded port', function () {
    ServiceApplication::query()->whereKey($this->serviceApplication->id)->update([
        'fqdn' => 'http://example.com:8080',
        'domain_port_overrides' => json_encode(['http://example.com' => 3000]),
    ]);

    expect($this->serviceApplication->fresh()->url)->toBe('http://example.com:3000');
});

it('initializes route state when mounting a service application directly', function () {
    Livewire::test(Index::class, [
        'serviceApplication' => $this->serviceApplication,
    ])
        ->assertSet('parameters', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'service_uuid' => $this->service->uuid,
            'stack_service_uuid' => $this->serviceApplication->uuid,
        ])
        ->assertSet('query', [])
        ->assertOk();
});

it('marks noindex changes as pending configuration', function () {
    $this->service->isConfigurationChanged(save: true);

    Livewire::test(Domains::class, ['service' => $this->service->fresh(['applications', 'server'])])
        ->call('toggleNoindexDomain', $this->serviceApplication->id, 'http://example.com:8000', true)
        ->assertDispatched('configurationChanged');

    expect($this->service->refresh()->isConfigurationChanged())->toBeTrue();
});

it('does not save a service application domain without validation through an advanced save action', function () {
    $this->server->settings->update(['is_logdrain_newrelic_enabled' => true, 'logdrain_newrelic_license_key' => 'license', 'logdrain_newrelic_base_uri' => 'https://log-api.newrelic.com/log/v1']);

    $component = Livewire::test(Index::class, ['serviceApplication' => $this->serviceApplication->fresh(), 'embedded' => true])
        ->set('fqdn', 'https://app.example.com/x`)||PathPrefix(`/');

    try {
        $component->call('instantSaveApplicationAdvanced');
    } catch (Throwable) {
        // A missing action is refused.
    }

    expect($this->serviceApplication->fresh()->fqdn)->not->toContain('PathPrefix');
});
