<?php

use App\Enums\ApplicationDeploymentStatus;
use App\Jobs\ApplicationDeploymentJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Sleep;

uses(RefreshDatabase::class);

it('builds and starts the application on a restart when a build-time variable references a remote secret', function (string $buildPack) {
    Server::flushIdentityMap();
    Queue::fake();
    Notification::fake();
    Sleep::fake();
    config(['constants.ssh.mux_enabled' => false]);
    InstanceSettings::forceCreate(['id' => 0]);

    $team = Team::factory()->create();
    $key = PrivateKey::factory()->create(['team_id' => $team->id]);
    $server = Server::factory()->create(['team_id' => $team->id, 'private_key_id' => $key->id, 'ip' => '203.0.113.54']);
    $server->settings->forceFill([
        'is_reachable' => true,
        'is_usable' => true,
        'ssh_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl',
    ])->saveQuietly();
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = $project->environments()->first() ?? Environment::factory()->create(['project_id' => $project->id]);
    $application = new Application;
    $application->forceFill([
        'name' => 'restart-remote-secret',
        'git_repository' => 'https://github.com/coollabsio/coolify-examples',
        'git_branch' => 'main',
        'build_pack' => $buildPack,
        'ports_exposes' => '3000',
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ])->save();
    EnvironmentVariable::create([
        'key' => 'API_KEY',
        'value' => '{{ vault.API_KEY }}',
        'is_buildtime' => true,
        'resourceable_type' => Application::class,
        'resourceable_id' => $application->id,
    ]);
    $token = IntegrationToken::factory()->create(['team_id' => $team->id, 'provider' => 'doppler', 'capabilities' => ['secrets']]);
    $application->secretManagerLink()->create(['integration_token_id' => $token->id]);
    Http::fake(['https://api.doppler.com/v3/configs/config/secrets/download*' => Http::response(['API_KEY' => 'remote-api-key'])]);

    // The last deployment of the same commit finished, so its image is reused when nothing changed.
    $previous = ApplicationDeploymentQueue::create([
        'application_id' => $application->id,
        'deployment_uuid' => 'restartsecretprevious001',
        'server_id' => $server->id,
        'destination_id' => $destination->id,
        'commit' => str_repeat('a', 40),
        'pull_request_id' => 0,
        'status' => ApplicationDeploymentStatus::FINISHED->value,
    ]);
    $application->markDeploymentConfigurationApplied($previous);

    $sent = [];
    fakeRemoteProcesses(['*' => function (PendingProcess $process) use (&$sent) {
        $script = remoteProcessScript($process);
        $sent[] = $script;

        return Process::result(output: match (true) {
            str_contains($script, 'docker version --format') => '27.0.1',
            str_contains($script, 'docker buildx version') => 'available',
            str_contains($script, 'echo $HOME') => '/root',
            // The image of the running commit is on the server.
            str_contains($script, 'docker images -q') => 'sha256:0123456789ab',
            default => '',
        });
    }]);

    $restart = ApplicationDeploymentQueue::create([
        'application_id' => $application->id,
        'deployment_uuid' => 'restartsecret00000000001',
        'server_id' => $server->id,
        'destination_id' => $destination->id,
        'commit' => str_repeat('a', 40),
        'pull_request_id' => 0,
        'restart_only' => true,
        'status' => ApplicationDeploymentStatus::IN_PROGRESS->value,
    ]);

    $job = new ApplicationDeploymentJob($restart->id);
    try {
        $job->handle();
    } catch (Throwable $e) {
        $job->failed($e);
    }

    $restart->refresh();
    expect($restart->status)->toBe(ApplicationDeploymentStatus::FINISHED->value)
        ->and($restart->logs)->toContain('Remote build-time secrets are configured. Running the build to check for updated values.')
        ->and(collect($sent)->contains(fn (string $script) => str_contains($script, ' up --build -d')))->toBeTrue();
})->with(['railpack', 'nixpacks', 'static']);
