<?php

use App\Livewire\Project\Application\General;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Livewire\Livewire;

uses(RefreshDatabase::class);

const GENERAL_SERVICE_DOMAIN_MAP_COMPOSE = "services:\n  web:\n    image: nginx:alpine\n  api:\n    image: nginx:alpine\n";

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0, 'is_dns_validation_enabled' => false]);
    config(['constants.ssh.mux_enabled' => false, 'app.maintenance.store' => 'array']);
    Process::fake(fn () => Process::result(output: GENERAL_SERVICE_DOMAIN_MAP_COMPOSE));

    $this->team = Team::factory()->create();
    $server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $otherProject = Project::factory()->create(['team_id' => $this->team->id]);

    $this->composeApplication = Application::factory()->create([
        'environment_id' => Environment::factory()->create(['project_id' => $this->project->id])->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockercompose',
        'git_repository' => 'https://github.com/coollabsio/compose-app',
        'git_branch' => 'main',
        'base_directory' => '/',
        'docker_compose_location' => '/docker-compose.yaml',
        'docker_compose_raw' => GENERAL_SERVICE_DOMAIN_MAP_COMPOSE,
    ])->fresh();

    $this->shop = Application::factory()->create([
        'name' => 'shop',
        'environment_id' => Environment::factory()->create(['project_id' => $otherProject->id])->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockerfile',
        'fqdn' => 'https://shop.example.com',
        'ports_exposes' => '80',
    ])->fresh();
});

test('a member with write on one project cannot store an unvalidated service domain map from the General form', function () {
    $member = User::factory()->create();
    $this->team->members()->attach($member->id, [
        'role' => 'member',
        'access' => json_encode([['scope' => 'project', 'uuid' => $this->project->uuid, 'levels' => ['read', 'write']]]),
    ]);
    $this->actingAs($member);
    session(['currentTeam' => $this->team]);

    try {
        Livewire::test(General::class, ['application' => $this->composeApplication])
            ->set('parsedServiceDomains', ['web' => ['domain' => ['not a string']]])
            ->call('generateDomain', 'api');
    } catch (Throwable) {
        // The request fails; only the stored state matters.
    }

    expect($this->composeApplication->fresh()->docker_compose_domains)->toBeNull();
});

test('a stored service domain that is not a string does not break the domain checks of the team', function () {
    $owner = User::factory()->create();
    $this->team->members()->attach($owner->id, ['role' => 'owner']);
    $this->actingAs($owner);
    session(['currentTeam' => $this->team]);
    $this->composeApplication->update(['docker_compose_domains' => json_encode(['web' => ['domain' => ['not a string']]])]);

    expect(checkDomainUsage(resource: $this->shop)['hasConflicts'])->toBeFalse()
        ->and(checkDomainUsage(domain: 'https://other.example.com')['hasConflicts'])->toBeFalse();
});
