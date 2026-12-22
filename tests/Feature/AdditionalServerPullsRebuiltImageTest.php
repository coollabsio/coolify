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
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Sleep;

uses(RefreshDatabase::class);

it('pulls the image of the main server on an additional server that has an image with the same tag', function (string $buildPack) {
    Server::flushIdentityMap();
    Queue::fake();
    Notification::fake();
    Sleep::fake();
    config(['constants.ssh.mux_enabled' => false]);
    InstanceSettings::forceCreate(['id' => 0]);

    $team = Team::factory()->create();
    $key = PrivateKey::factory()->create(['team_id' => $team->id]);
    $hostKey = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl';
    $mainServer = Server::factory()->create(['team_id' => $team->id, 'private_key_id' => $key->id, 'ip' => '203.0.113.10']);
    $extraServer = Server::factory()->create(['team_id' => $team->id, 'private_key_id' => $key->id, 'ip' => '203.0.113.11']);
    foreach ([$mainServer, $extraServer] as $server) {
        $server->settings->forceFill(['is_reachable' => true, 'is_usable' => true, 'ssh_host_key' => $hostKey])->saveQuietly();
    }
    $mainDestination = StandaloneDocker::where('server_id', $mainServer->id)->firstOrFail();
    $extraDestination = StandaloneDocker::where('server_id', $extraServer->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = $project->environments()->first() ?? Environment::factory()->create(['project_id' => $project->id]);
    $application = new Application;
    $application->forceFill([
        'name' => 'multi-server-app',
        'git_repository' => 'https://github.com/coollabsio/coolify-examples',
        'git_branch' => 'main',
        'build_pack' => $buildPack,
        'ports_exposes' => '3000',
        'docker_registry_image_name' => 'registry.example.com/multi-app',
        'environment_id' => $environment->id,
        'destination_id' => $mainDestination->id,
        'destination_type' => $mainDestination->getMorphClass(),
    ])->save();
    $application->additional_networks()->attach($extraDestination->id, ['server_id' => $extraServer->id]);

    $sent = [];
    fakeRemoteProcesses(['*' => function (PendingProcess $process) use (&$sent) {
        $script = remoteProcessScript($process);
        $sent[] = $script;

        return Process::result(output: match (true) {
            str_contains($script, 'docker version --format') => '27.0.1',
            str_contains($script, 'echo $HOME') => '/root',
            // An image of an earlier build of the same commit is on the additional server.
            str_contains($script, 'docker images -q') => 'sha256:0123456789ab',
            default => '',
        });
    }]);

    $deployment = ApplicationDeploymentQueue::create([
        'application_id' => $application->id,
        'deployment_uuid' => 'additionalserverpull00001',
        'server_id' => $extraServer->id,
        'destination_id' => $extraDestination->id,
        'commit' => str_repeat('a', 40),
        'pull_request_id' => 0,
        'status' => ApplicationDeploymentStatus::IN_PROGRESS->value,
    ]);

    $job = new ApplicationDeploymentJob($deployment->id);
    try {
        $job->handle();
    } catch (Throwable $e) {
        $job->failed($e);
    }

    $image = 'registry.example.com/multi-app:'.str_repeat('a', 40);
    expect($deployment->fresh()->status)->toBe(ApplicationDeploymentStatus::FINISHED->value)
        ->and(collect($sent)->contains(fn (string $script) => str_contains($script, "docker pull '{$image}'")))->toBeTrue();
})->with(['railpack', 'static', 'dockerfile']);
