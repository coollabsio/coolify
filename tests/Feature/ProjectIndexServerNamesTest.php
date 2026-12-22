<?php

use App\Livewire\Project\Index;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0]));
    Server::flushIdentityMap();

    $this->team = Team::factory()->create(['show_boarding' => false]);
    $this->user = User::factory()->create();
    $this->user->teams()->attach($this->team, ['role' => 'owner']);
    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
});

function projectIndexServer(Team $team, string $name): StandaloneDocker
{
    $server = Server::factory()->create(['team_id' => $team->id, 'name' => $name]);

    return StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
}

function projectIndexApplication(Environment $environment, StandaloneDocker|SwarmDocker $destination): Application
{
    return Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
}

/** @return array<string, list<string>> */
function projectIndexServerNames(string $ui): array
{
    if ($ui === 'svelte') {
        $projects = test()->withoutVite()->get('/projects?ui=svelte')->assertOk()->viewData('page')['props']['projects'];

        return collect($projects)->pluck('serverNames', 'name')->all();
    }

    $serverNames = [];
    Livewire::test(Index::class)->assertViewHas('projectsJs', function (array $projects) use (&$serverNames): bool {
        $serverNames = collect($projects)->pluck('serverNames', 'name')->all();

        return true;
    });

    return $serverNames;
}

it('shows the distinct servers of all resources of each project', function (string $ui) {
    $alpha = projectIndexServer($this->team, 'alpha');
    $beta = projectIndexServer($this->team, 'beta');
    $gamma = projectIndexServer($this->team, 'gamma');
    $swarmServer = Server::factory()->create(['team_id' => $this->team->id, 'name' => 'swarm-1']);
    $swarm = SwarmDocker::query()->create(['name' => 'swarm', 'network' => 'coolify-overlay', 'server_id' => $swarmServer->id]);

    $shop = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'shop']);
    $production = Environment::factory()->create(['project_id' => $shop->id]);
    $staging = Environment::factory()->create(['project_id' => $shop->id]);
    $application = projectIndexApplication($production, $beta);
    projectIndexApplication($staging, $beta);
    projectIndexApplication($staging, $swarm);
    create_standalone_postgresql($staging->id, $alpha, ['name' => 'db']);
    $application->additional_servers()->attach($gamma->server_id, ['standalone_docker_id' => $gamma->id]);

    $blog = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'blog']);
    projectIndexApplication(Environment::factory()->create(['project_id' => $blog->id]), $alpha);

    Project::factory()->create(['team_id' => $this->team->id, 'name' => 'empty']);

    expect(projectIndexServerNames($ui))->toBe([
        'blog' => ['alpha'],
        'empty' => [],
        'shop' => ['alpha', 'beta', 'gamma', 'swarm-1'],
    ]);
})->with(['livewire', 'svelte']);

it('does not show a server of another team', function (string $ui) {
    $otherTeam = Team::factory()->create();
    $foreign = projectIndexServer($otherTeam, 'foreign');
    $project = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'shop']);
    projectIndexApplication(Environment::factory()->create(['project_id' => $project->id]), $foreign);

    expect(projectIndexServerNames($ui))->toBe(['shop' => []]);
})->with(['livewire', 'svelte']);
