<?php

use App\Enums\ApplicationDeploymentStatus;
use App\Livewire\Project\Application\DeploymentNavbar;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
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
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Queue::fake();
    config(['constants.ssh.mux_enabled' => false, 'cache.default' => 'array', 'app.maintenance.store' => 'array']);
    InstanceSettings::unguarded(fn () => InstanceSettings::create(['id' => 0]));

    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user->id, ['role' => 'owner']);
    session(['currentTeam' => $team]);
    $this->actingAs($user);

    $server = Server::factory()->create([
        'team_id' => $team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id,
    ]);
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    $this->application = Application::factory()->create([
        'environment_id' => Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $team->id])->id])->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $this->server = $server;
    $this->destination = $destination;
    Process::fake();
});

test('cancel does not change a deployment that already ended', function (ApplicationDeploymentStatus $status) {
    $deployment = ApplicationDeploymentQueue::create([
        'application_id' => $this->application->id,
        'deployment_uuid' => 'ended-deployment',
        'server_id' => $this->server->id,
        'destination_id' => $this->destination->id,
        'status' => $status->value,
        'logs' => null,
    ]);

    Livewire::test(DeploymentNavbar::class, ['application_deployment_queue' => $deployment])
        ->call('cancel')
        ->assertDispatched('info');

    expect($deployment->fresh()->status)->toBe($status->value)
        ->and($deployment->fresh()->logs)->toBeNull();
    Process::assertNothingRan();
})->with([
    'finished' => [ApplicationDeploymentStatus::FINISHED],
    'failed' => [ApplicationDeploymentStatus::FAILED],
    'cancelled' => [ApplicationDeploymentStatus::CANCELLED_BY_USER],
]);

test('cancel still cancels a queued deployment', function () {
    $deployment = ApplicationDeploymentQueue::create([
        'application_id' => $this->application->id,
        'deployment_uuid' => 'queued-deployment',
        'server_id' => $this->server->id,
        'destination_id' => $this->destination->id,
        'status' => ApplicationDeploymentStatus::QUEUED->value,
    ]);

    Livewire::test(DeploymentNavbar::class, ['application_deployment_queue' => $deployment])
        ->call('cancel');

    expect($deployment->fresh()->status)->toBe(ApplicationDeploymentStatus::CANCELLED_BY_USER->value);
});
