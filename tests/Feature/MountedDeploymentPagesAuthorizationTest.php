<?php

use App\Enums\ApplicationDeploymentStatus;
use App\Livewire\Project\Application\Deployment\Index;
use App\Livewire\Project\Application\Deployment\Show;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0]));
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'member']);
    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::query()->where('server_id', $this->server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
    $this->application = Application::factory()->create([
        'environment_id' => $this->environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $this->createDeployment = fn (string $uuid) => ApplicationDeploymentQueue::query()->forceCreate([
        'application_id' => $this->application->id,
        'deployment_uuid' => $uuid,
        'server_id' => $this->server->id,
        'server_name' => $this->server->name,
        'status' => ApplicationDeploymentStatus::FINISHED->value,
        'logs' => json_encode([['command' => null, 'output' => "log of {$uuid}", 'type' => 'stdout', 'timestamp' => '2026-10-01T10:00:00.000000Z', 'hidden' => false, 'batch' => 1, 'order' => 1]]),
    ]);
    ($this->createDeployment)('deployment-before-removal');
    $this->routeParameters = [
        'project_uuid' => $this->project->uuid,
        'environment_uuid' => $this->environment->uuid,
        'application_uuid' => $this->application->uuid,
    ];
});

afterEach(function () {
    Server::flushIdentityMap();
});

it('refuses the deployment history of an open page to a user removed from the team', function () {
    $component = Livewire::test(Index::class, $this->routeParameters);
    ($this->createDeployment)('deployment-after-removal');

    $this->team->members()->detach($this->user->id);
    $this->user->unsetRelation('teams');

    $component->call('reloadDeployments')->assertForbidden();
});

it('refuses the deployment log of an open page to a user removed from the team', function () {
    $component = Livewire::test(Show::class, $this->routeParameters + ['deployment_uuid' => 'deployment-before-removal']);
    ($this->createDeployment)('deployment-after-removal');

    $this->team->members()->detach($this->user->id);
    $this->user->unsetRelation('teams');

    $component->call('selectDeployment', 'deployment-after-removal')->assertForbidden();
});

it('keeps the deployment pages working for a member of the team', function () {
    ($this->createDeployment)('deployment-after-mount');

    Livewire::test(Index::class, $this->routeParameters)
        ->call('reloadDeployments')
        ->assertOk()
        ->assertSee('deployment-after-mount');
    Livewire::test(Show::class, $this->routeParameters + ['deployment_uuid' => 'deployment-before-removal'])
        ->call('selectDeployment', 'deployment-after-mount')
        ->assertOk()
        ->assertSee('log of deployment-after-mount');
});
