<?php

use App\Livewire\Project\Database\ScheduledBackups;
use App\Livewire\Project\Service\Configuration;
use App\Livewire\Project\Shared\EnvironmentVariable\All as EnvironmentVariables;
use App\Livewire\Project\Shared\ExecuteContainerCommand;
use App\Livewire\Project\Shared\Storages\All as Storages;
use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Routing\Events\RouteMatched;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Facades\Process;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    config(['app.maintenance.store' => 'array', 'constants.ssh.mux_enabled' => false]);
    Cache::flush();

    $this->team = Team::factory()->create();
    $owner = User::factory()->create();
    $owner->teams()->attach($this->team, ['role' => 'owner']);

    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $this->server->settings->update(['is_reachable' => true, 'is_usable' => true, 'is_terminal_enabled' => true]);
    $destination = StandaloneDocker::query()->where('server_id', $this->server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = $this->project->environments()->firstOrFail();

    $this->application = Application::factory()->create([
        'environment_id' => $this->environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    EnvironmentVariable::create([
        'key' => 'API_URL',
        'value' => 'https://api.example.com',
        'resourceable_type' => Application::class,
        'resourceable_id' => $this->application->id,
    ]);
    LocalPersistentVolume::create([
        'name' => 'app-data',
        'mount_path' => '/data',
        'resource_id' => $this->application->id,
        'resource_type' => $this->application->getMorphClass(),
    ]);
    $this->database = create_standalone_postgresql($this->environment->id, $destination);
    $this->service = Service::factory()->create([
        'environment_id' => $this->environment->id,
        'server_id' => $this->server->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    ServiceApplication::create(['service_id' => $this->service->id, 'name' => 'web', 'status' => 'running:healthy']);

    $this->sshCommands = collect();
    Process::fake(function ($process) {
        $this->sshCommands->push(remoteProcessScript($process));

        return Process::result(output: json_encode([
            'ID' => 'abc', 'Names' => $this->application->uuid, 'State' => 'running', 'Labels' => 'coolify.applicationId='.$this->application->id,
        ]));
    });

    // The page components read their records from the route. Livewire::test() mounts through its own route.
    $routeParameters = [
        'project_uuid' => $this->project->uuid,
        'environment_uuid' => $this->environment->uuid,
        'service_uuid' => $this->service->uuid,
        'application_uuid' => $this->application->uuid,
    ];
    Event::listen(RouteMatched::class, function (RouteMatched $event) use ($routeParameters): void {
        foreach ($routeParameters as $name => $value) {
            $event->route->setParameter($name, $value);
        }
    });

    $this->openPages = function (User $user): array {
        $this->actingAs($user);
        session(['currentTeam' => $this->team]);

        return [
            'environment variables' => [Livewire::test(EnvironmentVariables::class, ['resource' => $this->application]), 'loadEnvironmentVariables'],
            'database backups' => [Livewire::test(ScheduledBackups::class, ['database' => $this->database]), 'refreshScheduledBackups'],
            'service configuration' => [Livewire::test(Configuration::class), 'refreshServices'],
            'storages' => [Livewire::test(Storages::class, ['resource' => $this->application]), '$refresh'],
            'terminal container list' => [Livewire::test(ExecuteContainerCommand::class), 'loadContainers'],
        ];
    };
});

function teamUserWithOwnTeam(Team $team, string $role): User
{
    $user = User::factory()->create();
    $ownTeam = Team::factory()->create(['personal_team' => true]);
    $user->teams()->attach($ownTeam, ['role' => 'owner']);
    $user->teams()->attach($team, ['role' => $role]);

    return $user;
}

test('a removed admin gets 403 on the next update of every page that is still open', function () {
    $user = teamUserWithOwnTeam($this->team, 'admin');
    $pages = ($this->openPages)($user);

    $this->team->members()->detach($user->id);
    $user = $user->fresh();
    $this->actingAs($user);
    session(['currentTeam' => $user->teams()->firstOrFail()]);
    $this->sshCommands = collect();

    foreach ($pages as $page => [$component, $action]) {
        $component->call($action)->assertForbidden();
    }

    expect($this->sshCommands)->toBeEmpty();
});

test('an admin who stays in the team keeps using the open pages, also after switching to another team', function () {
    $user = teamUserWithOwnTeam($this->team, 'admin');
    $pages = ($this->openPages)($user);

    session(['currentTeam' => $user->teams()->where('personal_team', true)->firstOrFail()]);

    foreach ($pages as $page => [$component, $action]) {
        $component->call($action)->assertOk()->assertHasNoErrors();
    }

    expect($pages['terminal container list'][0]->get('containers'))->toHaveCount(1)
        ->and($pages['service configuration'][0]->get('applications'))->toHaveCount(1);
});

test('a read-only member keeps using the open pages', function () {
    $user = teamUserWithOwnTeam($this->team, 'member');
    $pages = ($this->openPages)($user);
    unset($pages['terminal container list']);

    foreach ($pages as $page => [$component, $action]) {
        $component->call($action)->assertOk();
    }

    $pages['environment variables'][0]->assertSee('API_URL');
    $pages['storages'][0]->assertSee('app-data');
});
