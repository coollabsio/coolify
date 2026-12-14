<?php

use App\Jobs\ApplicationDeploymentJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Sleep;

uses(RefreshDatabase::class);

/**
 * The health check follows the Docker start period: Docker reports "starting" until a probe passes,
 * and counts failed probes only after the start period (https://github.com/coollabsio/coolify/issues/2332).
 */
beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0]));

    $team = Team::factory()->create();
    $privateKey = PrivateKey::factory()->create(['team_id' => $team->id]);
    $server = Server::factory()->create(['team_id' => $team->id, 'private_key_id' => $privateKey->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = $project->environments()->first()
        ?? Environment::factory()->create(['project_id' => $project->id]);
    $this->application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockerfile',
        'status' => 'exited',
        'health_check_enabled' => true,
        'health_check_start_period' => 60,
        'health_check_interval' => 5,
        'health_check_timeout' => 5,
        'health_check_retries' => 3,
    ]);

    $this->deployment = ApplicationDeploymentQueue::create([
        'application_id' => $this->application->id,
        'deployment_uuid' => fake()->uuid(),
        'status' => 'in_progress',
        'server_id' => $server->id,
        'destination_id' => $destination->id,
        'commit' => 'HEAD',
        'pull_request_id' => 0,
    ]);

    Queue::fake();
    Notification::fake();
    Sleep::fake();
});

function fakeHealthStatuses(array $statuses): void
{
    $sequence = Process::sequence()->dontFailWhenEmpty();
    foreach ($statuses as $status) {
        $sequence->push(Process::result(output: "\"{$status}\"\n"));
    }
    fakeRemoteProcesses([
        '*State.Health.Status*' => fn () => $sequence(),
    ]);
}

function runHealthCheck(ApplicationDeploymentQueue $deployment): void
{
    $job = new ApplicationDeploymentJob($deployment->id);
    (fn () => $this->health_check())->call($job);
}

it('does not wait for the whole start period when the container becomes healthy early', function () {
    fakeHealthStatuses(['starting', 'healthy']);

    runHealthCheck($this->deployment);

    expect($this->application->fresh()->status)->toStartWith('running');
    Sleep::assertSequence([Sleep::for(5)->seconds()]);
});

it('does not count probes in the start period towards the retries', function () {
    // 60 s start period with a 5 s interval: Docker can report "starting" for 12 polls or more.
    fakeHealthStatuses([...array_fill(0, 14, 'starting'), 'healthy']);

    runHealthCheck($this->deployment);

    expect($this->application->fresh()->status)->toStartWith('running');
});

it('stops polling when the container is unhealthy', function () {
    fakeHealthStatuses(['starting', 'unhealthy']);

    runHealthCheck($this->deployment);

    expect($this->application->fresh()->status)->not->toStartWith('running');
    Sleep::assertSleptTimes(1);
});

it('stops polling after the start period and all retries when Docker keeps reporting starting', function () {
    fakeHealthStatuses(array_fill(0, 100, 'starting'));

    runHealthCheck($this->deployment);

    expect($this->application->fresh()->status)->not->toStartWith('running');
    // 60 s start period + (3 retries + 1 probe that started in the start period) * (5 s interval + 5 s timeout) = 100 s.
    Sleep::assertSleptTimes(20);
});
