<?php

use App\Exceptions\DeploymentException;
use App\Livewire\Project\Application\Heading;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

const STORED_COMPOSE_WITHOUT_REFERENCE = "services:\n  web:\n    image: nginx:alpine\n";
const REPOSITORY_COMPOSE_WITH_REFERENCE = "services:\n  web:\n    image: nginx:alpine\n    environment:\n      API_TOKEN: '{{team.TEAM_KEY}}'\n";

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    config(['constants.ssh.mux_enabled' => false]);
    Queue::fake();

    $this->team = Team::factory()->create();
    $server = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id]);
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $this->team->id])->id]);
    SharedEnvironmentVariable::create(['key' => 'TEAM_KEY', 'value' => 'team-secret', 'type' => 'team', 'team_id' => $this->team->id, 'is_shown_once' => true]);

    $this->application = Application::factory()->create([
        'environment_id' => $environment->id,
        'build_pack' => 'dockercompose',
        'git_repository' => 'https://github.com/coollabsio/compose-app',
        'git_branch' => 'main',
        'base_directory' => '/',
        'docker_compose_location' => '/docker-compose.yml',
        'docker_compose_raw' => STORED_COMPOSE_WITHOUT_REFERENCE,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ])->fresh();

    // The server prints the Compose file of the repository.
    Process::fake(fn ($process) => Process::result(output: str_contains(implode(' ', (array) remoteProcessScript($process)), 'git ls-tree') ? REPOSITORY_COMPOSE_WITH_REFERENCE : ''));
});

it('does not load a new shared variable reference from the repository without a logged-in user', function () {
    expect(fn () => $this->application->loadComposeFile())
        ->toThrow(DeploymentException::class, 'adds a reference to the shared variable team.TEAM_KEY, and no user is logged in');

    expect($this->application->fresh()->docker_compose_raw)->toBe(STORED_COMPOSE_WITHOUT_REFERENCE);
});

it('does not load a shared variable reference hidden with YAML escapes without a logged-in user', function () {
    $escaped = "services:\n  web:\n    image: nginx:alpine\n    environment:\n      API_TOKEN: \"\\u007b\\u007bteam.TEAM_KEY\\u007d\\u007d\"\n";
    Process::fake(fn ($process) => Process::result(output: str_contains(implode(' ', (array) remoteProcessScript($process)), 'git ls-tree') ? $escaped : ''));

    expect(fn () => $this->application->loadComposeFile())
        ->toThrow(DeploymentException::class, 'adds a reference to the shared variable team.TEAM_KEY, and no user is logged in');

    expect($this->application->fresh()->docker_compose_raw)->toBe(STORED_COMPOSE_WITHOUT_REFERENCE);
});

it('loads a shared variable reference from the repository that the stored Compose file already has', function () {
    $this->application->forceFill(['docker_compose_raw' => REPOSITORY_COMPOSE_WITH_REFERENCE])->saveQuietly();

    $this->application->loadComposeFile();

    expect($this->application->fresh()->docker_compose_raw)->toContain('{{team.TEAM_KEY}}');
});

it('loads a new shared variable reference from the repository for a user who can read the variable', function () {
    $owner = User::factory()->create();
    $this->team->members()->attach($owner, ['role' => 'owner']);
    $this->actingAs($owner);

    $this->application->loadComposeFile();

    expect($this->application->fresh()->docker_compose_raw)->toContain('{{team.TEAM_KEY}}');
});

it('does not load a new shared variable reference from the repository for a member who cannot read the variable', function () {
    $member = User::factory()->create();
    $this->team->members()->attach($member, ['role' => 'member']);
    $this->actingAs($member);

    expect(fn () => $this->application->loadComposeFile())
        ->toThrow(DeploymentException::class, 'You cannot reference the shared variable team.TEAM_KEY');

    expect($this->application->fresh()->docker_compose_raw)->toBe(STORED_COMPOSE_WITHOUT_REFERENCE);
});

it('does not load a new shared variable reference when an owner only opens the page, but loads it on the button', function () {
    $owner = User::factory()->create();
    $this->team->members()->attach($owner, ['role' => 'owner']);
    $this->actingAs($owner);
    session(['currentTeam' => $this->team]);
    $this->application->forceFill(['docker_compose_raw' => null])->saveQuietly();

    $heading = Livewire::test(Heading::class, ['application' => $this->application, 'activeRouteName' => 'project.application.configuration'])
        ->call('loadComposeFile', true)
        ->assertDispatched('error')
        ->assertNotDispatched('composeFileLoaded');

    expect($this->application->fresh()->docker_compose_raw)->toBeNull();

    $heading->call('loadComposeFile')->assertDispatched('composeFileLoaded');

    expect($this->application->fresh()->docker_compose_raw)->toContain('{{team.TEAM_KEY}}');
});

it('loads a Compose file without shared variable references when an owner opens the page', function () {
    Process::fake(fn ($process) => Process::result(output: str_contains(implode(' ', (array) remoteProcessScript($process)), 'git ls-tree') ? STORED_COMPOSE_WITHOUT_REFERENCE : ''));
    $owner = User::factory()->create();
    $this->team->members()->attach($owner, ['role' => 'owner']);
    $this->actingAs($owner);
    session(['currentTeam' => $this->team]);
    $this->application->forceFill(['docker_compose_raw' => null])->saveQuietly();

    Livewire::test(Heading::class, ['application' => $this->application, 'activeRouteName' => 'project.application.configuration'])
        ->call('loadComposeFile', true)
        ->assertDispatched('composeFileLoaded');

    expect($this->application->fresh()->docker_compose_raw)->toBe(trim(STORED_COMPOSE_WITHOUT_REFERENCE));
});
