<?php

use App\Enums\ApplicationDeploymentStatus;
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
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Storage;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Queue::fake();
    Storage::fake('ssh-keys');
    Storage::fake('ssh-mux');
    config(['constants.ssh.mux_enabled' => false, 'cache.default' => 'array']);

    $settings = new InstanceSettings;
    $settings->id = 0;
    $settings->save();

    $team = Team::factory()->create();
    $privateKey = PrivateKey::factory()->create(['team_id' => $team->id]);
    $server = Server::factory()->create(['team_id' => $team->id, 'private_key_id' => $privateKey->id, 'ip' => '203.0.113.10']);
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $team->id])->id]);
    $application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);

    $this->deployment = ApplicationDeploymentQueue::create([
        'application_id' => $application->id,
        'deployment_uuid' => 'ended-deployment-uuid',
        'server_id' => $server->id,
        'destination_id' => $destination->id,
        'status' => ApplicationDeploymentStatus::IN_PROGRESS->value,
    ]);

    $this->remoteCommands = [];
    Process::fake(function (PendingProcess $process) {
        $this->remoteCommands[] = remoteProcessScript($process);

        return Process::result('');
    });
});

afterEach(function () {
    Server::flushIdentityMap();
});

test('a job picked up after its deployment ended does not deploy', function (ApplicationDeploymentStatus $endedStatus) {
    $job = new ApplicationDeploymentJob($this->deployment->id);
    // For example, app:init at a Coolify restart marks the deployment failed while its job waits in Redis.
    $finishedAt = now()->subMinute()->startOfSecond();
    $this->deployment->update(['status' => $endedStatus->value, 'finished_at' => $finishedAt]);

    $job->handle();

    $this->deployment->refresh();
    expect($this->deployment->status)->toBe($endedStatus->value)
        ->and($this->deployment->finished_at->equalTo($finishedAt))->toBeTrue()
        ->and($this->deployment->horizon_job_worker)->toBeNull()
        ->and($this->remoteCommands)->toBe([])
        ->and($this->deployment->logs)->toContain("The deployment is already {$endedStatus->value}, so it does not run.");
})->with([
    'failed' => [ApplicationDeploymentStatus::FAILED],
    'finished' => [ApplicationDeploymentStatus::FINISHED],
    'skipped' => [ApplicationDeploymentStatus::SKIPPED],
]);
