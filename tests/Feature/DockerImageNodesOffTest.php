<?php

use App\Livewire\Project\New\DockerImage;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Queue::fake();
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0]));
    setNodesEnabled(false);

    $user = User::factory()->create();
    $team = Team::factory()->create();
    $user->teams()->attach($team, ['role' => 'owner']);
    $server = Server::factory()->create(['team_id' => $team->id]);
    $this->project = Project::factory()->create(['team_id' => $team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
    $this->destination = StandaloneDocker::factory()->create(['server_id' => $server->id, 'network' => 'coolify-nodes-off']);

    $this->actingAs($user);
    session(['currentTeam' => $team]);
});

function dockerImageForm(): mixed
{
    return Livewire::withUrlParams(['destination' => test()->destination->uuid])
        ->test(DockerImage::class, ['project_uuid' => test()->project->uuid, 'environment_uuid' => test()->environment->uuid]);
}

it('shows the v4 form without cluster deployment targets while Nodes are off', function () {
    dockerImageForm()
        ->assertDontSee('Deployment target')
        ->assertDontSee('cluster')
        // submit() creates the v4 application on this destination.
        ->assertSet('deploymentTarget', 'destination:'.$this->destination->uuid);
});

it('shows the deployment targets while Nodes are on', function () {
    setNodesEnabled(true);

    dockerImageForm()->assertSee('Deployment target');
});
