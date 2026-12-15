<?php

use App\Livewire\Project\Shared\Logs;
use App\Livewire\Server\Resources as ServerResources;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Storage;

uses(RefreshDatabase::class);

function runtimeLogsApplication(): array
{
    InstanceSettings::forceCreate(['id' => 0]);
    $user = User::factory()->create();
    $team = Team::factory()->create();
    $user->teams()->attach($team, ['role' => 'owner']);
    test()->actingAs($user);
    session(['currentTeam' => $team]);

    $server = Server::factory()->create(['team_id' => $team->id]);
    $server->settings->update(['is_reachable' => true, 'is_usable' => true]);
    $destination = $server->standaloneDockers()->firstOrFail();
    $environment = Environment::factory()->create([
        'project_id' => Project::factory()->create(['team_id' => $team->id])->id,
    ]);
    $application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);

    return [$team, $server, $application];
}

it('reloads containers after a status check when the first load found none', function () {
    [$team, $server, $application] = runtimeLogsApplication();
    $server->settings->update(['is_swarm_manager' => true]);

    $component = new Logs;
    $component->resource = $application;
    $component->servers = collect([$server]);

    // The first load happened while no container was running (for example during a redeploy).
    $component->serverContainers = [$server->id => []];
    $component->containersLoaded = true;

    $listener = $component->getListeners()["echo-private:team.{$team->id},ServiceChecked"];
    expect($listener)->toBe('loadAllContainers');

    $component->{$listener}();

    expect($component->serverContainers[$server->id])->toHaveCount(1)
        ->and($component->serverContainers[$server->id][0]['Names'])->toBe($application->uuid.'_'.$application->uuid);
});

it('keeps the container lookup error instead of reporting no running containers', function () {
    Storage::fake('ssh-keys');
    Storage::fake('ssh-mux');
    [, $server, $application] = runtimeLogsApplication();
    // A server without its private key fails the SSH lookup before any command runs.
    $server->updateQuietly(['private_key_id' => 999999]);

    $component = new Logs;
    $component->resource = $application;
    $component->servers = collect([$server]);
    $component->loadAllContainers();

    expect($component->serverContainers[$server->id])->toBe([])
        ->and($component->serverErrors[$server->id])->toContain('No query results for model [App\\Models\\PrivateKey]');

    $html = view('livewire.project.shared.logs', [
        'type' => null,
        'resource' => $application,
        'servers' => $component->servers,
        'serverContainers' => $component->serverContainers,
        'serverErrors' => $component->serverErrors,
        'containersLoaded' => true,
    ])->render();

    expect($html)->toContain('Could not load containers')
        ->and($html)->toContain('No query results for model [App\\Models\\PrivateKey]')
        ->and($html)->not->toContain('No containers are running');
});

it('selects the requested service for the selected deployment', function () {
    [$team, $server, $application] = runtimeLogsApplication();
    $edge = Server::factory()->create(['team_id' => $team->id, 'name' => 'Edge']);

    $component = new Logs;
    $component->resource = $application;
    $component->type = 'application';
    $component->servers = collect([$server, $edge]);
    $component->serverContainers = [
        $server->id => [
            ['ID' => 'app', 'Names' => 'app', 'State' => 'running', 'Labels' => 'coolify.pullRequestId=0,com.docker.compose.service=web'],
            ['ID' => 'preview-web', 'Names' => 'app-pr-12-web', 'State' => 'running', 'Labels' => 'coolify.pullRequestId=12,com.docker.compose.service=web'],
            ['ID' => 'preview-api', 'Names' => 'app-pr-12-api', 'State' => 'running', 'Labels' => 'coolify.pullRequestId=12,com.docker.compose.service=api'],
        ],
        $edge->id => [
            ['ID' => 'edge-app', 'Names' => 'edge-app', 'State' => 'running', 'Labels' => 'coolify.pullRequestId=0,com.docker.compose.service=web'],
        ],
    ];
    $component->containersLoaded = true;
    $component->pullRequestId = '12';
    $component->updatedPullRequestId();

    expect($component->service)->toBe('api');
});

it('clears the service selection when production is the only container', function () {
    [, $server, $application] = runtimeLogsApplication();

    $component = new Logs;
    $component->resource = $application;
    $component->type = 'application';
    $component->servers = collect([$server]);
    $component->serverContainers = [
        $server->id => [
            ['ID' => 'app', 'Names' => 'app', 'State' => 'running', 'Labels' => 'coolify.pullRequestId=0'],
        ],
    ];
    $component->containersLoaded = true;
    $component->syncLogSelection();

    expect($component->service)->toBe('');
});

it('merges every container of a service across servers', function () {
    [$team, $server, $application] = runtimeLogsApplication();
    $server->update(['name' => 'Frankfurt']);
    $edge = Server::factory()->create(['team_id' => $team->id, 'name' => 'Helsinki']);

    $component = new Logs;
    $component->resource = $application;
    $component->type = 'application';
    $component->servers = collect([$server, $edge]);
    $component->serverContainers = [
        $server->id => [
            ['ID' => 'web-new', 'Names' => 'web-new', 'State' => 'running', 'Labels' => 'coolify.pullRequestId=0,com.docker.compose.service=web'],
            ['ID' => 'web-old', 'Names' => 'web-old', 'State' => 'exited', 'Labels' => 'coolify.pullRequestId=0,com.docker.compose.service=web'],
        ],
        $edge->id => [
            ['ID' => 'web-edge', 'Names' => 'web-edge', 'State' => 'running', 'Labels' => 'coolify.pullRequestId=0,com.docker.compose.service=web'],
        ],
    ];
    $component->containersLoaded = true;
    $component->syncLogSelection();

    expect($component->service)->toBe('');

    expect($component->render()->getData()['targets']['sources'])->toBe([
        ['server' => $server->uuid, 'container' => 'web-new', 'label' => 'Frankfurt web-new'],
        ['server' => $server->uuid, 'container' => 'web-old', 'label' => 'Frankfurt web-old'],
        ['server' => $edge->uuid, 'container' => 'web-edge', 'label' => 'Helsinki'],
    ]);
});

function runtimeLogsContainerRecord(string $name): string
{
    return json_encode([
        'ID' => 'abc123',
        'Names' => $name,
        'State' => 'running',
        'Image' => 'app:latest',
        'Mounts' => '/data',
        'Labels' => 'traefik.http.middlewares.auth.basicauth.users=admin:zzfix-label-hash,coolify.pullRequestId=0,com.docker.compose.service=web',
    ]);
}

it('does not keep the labels of the containers in the logs page state', function () {
    Storage::fake('ssh-keys');
    Storage::fake('ssh-mux');
    [$team, $server, $application] = runtimeLogsApplication();
    $server->update(['private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id]);
    fakeRemoteProcesses(['*docker ps*' => Process::result(runtimeLogsContainerRecord($application->uuid.'-000000'))]);

    $component = new Logs;
    $component->resource = $application;
    $component->type = 'application';
    $component->servers = collect([$server->fresh()]);
    $component->loadAllContainers();

    expect(json_encode($component->serverContainers))->not->toContain('zzfix-label-hash')->not->toContain('basicauth')
        ->and($component->render()->getData()['targets']['sources'])->toBe([
            ['server' => $server->uuid, 'container' => $application->uuid.'-000000', 'label' => $application->uuid.'-000000'],
        ]);
});

it('does not keep the labels of unmanaged containers in the server resources page state', function () {
    Storage::fake('ssh-keys');
    Storage::fake('ssh-mux');
    [$team, $server] = runtimeLogsApplication();
    $server->update(['private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id]);
    fakeRemoteProcesses(['*docker ps*' => Process::result(runtimeLogsContainerRecord('portainer'))]);

    $component = new ServerResources;
    $component->server = $server->fresh();
    $component->loadUnmanagedContainers();

    expect(json_encode($component->unmanagedContainers))->not->toContain('zzfix-label-hash')
        ->and($component->unmanagedContainers)->toEqual([['ID' => 'abc123', 'Names' => 'portainer', 'Image' => 'app:latest', 'State' => 'running']]);
});
