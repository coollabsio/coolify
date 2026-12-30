<?php

use App\Enums\ApplicationDeploymentStatus;
use App\Jobs\ApplicationDeploymentJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Sleep;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Queue::fake();
    Notification::fake();
    Sleep::fake();
    config(['constants.ssh.mux_enabled' => false]);
    InstanceSettings::forceCreate(['id' => 0]);

    $team = Team::factory()->create();
    $key = PrivateKey::factory()->create(['team_id' => $team->id]);
    $this->server = Server::factory()->create(['team_id' => $team->id, 'private_key_id' => $key->id, 'ip' => '203.0.113.54']);
    $this->server->settings->forceFill([
        'is_reachable' => true,
        'is_usable' => true,
        'ssh_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl',
    ])->saveQuietly();
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $this->environment = $project->environments()->first() ?? Environment::factory()->create(['project_id' => $project->id]);
    $this->shared = SharedEnvironmentVariable::create(['key' => 'API_URL', 'value' => 'https://old.example.com', 'type' => 'team', 'team_id' => $team->id]);
});

function sharedVariableTestApplication(string $buildPack): Application
{
    $application = new Application;
    $application->forceFill([
        'name' => 'shared-variable-build',
        'git_repository' => 'https://github.com/coollabsio/coolify-examples',
        'git_branch' => 'main',
        'build_pack' => $buildPack,
        'ports_exposes' => '3000',
        'environment_id' => test()->environment->id,
        'destination_id' => test()->destination->id,
        'destination_type' => test()->destination->getMorphClass(),
    ])->save();
    EnvironmentVariable::create([
        'key' => 'API_URL',
        'value' => '{{ team.API_URL }}',
        'is_buildtime' => true,
        'resourceable_type' => Application::class,
        'resourceable_id' => $application->id,
    ]);

    // The last deployment of the same commit finished, so its image is on the server.
    $previous = ApplicationDeploymentQueue::create([
        'application_id' => $application->id,
        'deployment_uuid' => 'sharedvariableprevious01',
        'server_id' => test()->server->id,
        'destination_id' => test()->destination->id,
        'commit' => str_repeat('a', 40),
        'pull_request_id' => 0,
        'status' => ApplicationDeploymentStatus::FINISHED->value,
    ]);
    $application->markDeploymentConfigurationApplied($previous);

    return $application;
}

/**
 * Redeploys the same commit and returns the deployment log.
 */
function redeploySharedVariableTestApplication(Application $application): string
{
    fakeRemoteProcesses(['*' => fn (PendingProcess $process) => Process::result(output: match (true) {
        str_contains(remoteProcessScript($process), 'docker version --format') => '27.0.1',
        str_contains(remoteProcessScript($process), 'docker buildx version') => 'available',
        str_contains(remoteProcessScript($process), 'echo $HOME') => '/root',
        str_contains(remoteProcessScript($process), 'docker images -q') => 'sha256:0123456789ab',
        default => '',
    })]);

    $deployment = ApplicationDeploymentQueue::create([
        'application_id' => $application->id,
        'deployment_uuid' => 'sharedvariableredeploy01',
        'server_id' => test()->server->id,
        'destination_id' => test()->destination->id,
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

    $deployment->refresh();
    expect($deployment->status)->toBe(ApplicationDeploymentStatus::FINISHED->value);

    return $deployment->logs;
}

it('builds the image again when a shared variable of a build-time variable changed', function (string $buildPack) {
    $application = sharedVariableTestApplication($buildPack);
    test()->shared->update(['value' => 'https://new.example.com']);

    expect(redeploySharedVariableTestApplication($application))
        ->toContain('Build configuration changed. Rebuilding image.')
        ->not->toContain('Build step skipped.');
})->with(['railpack', 'static']);

it('reuses the image when the shared variable of a build-time variable did not change', function () {
    $application = sharedVariableTestApplication('static');

    expect(redeploySharedVariableTestApplication($application))->toContain('Build step skipped.');
});

it('reuses the image after an upgrade from a deployment that recorded no shared variables', function () {
    $application = sharedVariableTestApplication('static');
    $previous = ApplicationDeploymentQueue::where('deployment_uuid', 'sharedvariableprevious01')->firstOrFail();
    $snapshot = $previous->configuration_snapshot;
    unset($snapshot['sections']['shared_variables']);
    $previous->update(['configuration_snapshot' => $snapshot]);

    expect(redeploySharedVariableTestApplication($application))->toContain('Build step skipped.');
});

it('builds a Railpack image with the new start command when only the start command changed', function () {
    $application = sharedVariableTestApplication('railpack');
    $application->update(['start_command' => 'node other.js']);

    expect(redeploySharedVariableTestApplication($application))
        ->toContain('Build configuration changed. Rebuilding image.')
        ->not->toContain('Build step skipped.');
    Process::assertRan(fn (PendingProcess $process): bool => str_contains(remoteProcessScript($process), 'railpack prepare')
        && str_contains(remoteProcessScript($process), 'node other.js'));
});

/**
 * A deployment of an application of sharedVariableTestApplication() that did not reach the end.
 */
function unfinishedSharedVariableTestDeployment(Application $application, ApplicationDeploymentStatus $status, string $commit, int $pullRequestId = 0): void
{
    ApplicationDeploymentQueue::create([
        'application_id' => $application->id,
        'deployment_uuid' => 'sharedvariableunfinished',
        'server_id' => test()->server->id,
        'destination_id' => test()->destination->id,
        'commit' => $commit,
        'pull_request_id' => $pullRequestId,
        'status' => $status->value,
    ]);
}

it('builds the image again after a later deployment of the same commit did not finish', function (ApplicationDeploymentStatus $status) {
    $application = sharedVariableTestApplication('railpack');
    unfinishedSharedVariableTestDeployment($application, $status, str_repeat('a', 40));

    expect(redeploySharedVariableTestApplication($application))
        ->toContain('A later deployment of this commit did not finish. Rebuilding image.')
        ->not->toContain('Build step skipped.');

    // The deployment above finished, so its image has the current settings.
    ApplicationDeploymentQueue::where('deployment_uuid', 'sharedvariableredeploy01')->update(['deployment_uuid' => 'sharedvariablerebuilt001']);
    expect(redeploySharedVariableTestApplication($application))->toContain('Build step skipped.');
})->with([
    'failed' => ApplicationDeploymentStatus::FAILED,
    'cancelled' => ApplicationDeploymentStatus::CANCELLED_BY_USER,
]);

it('reuses the image when the unfinished deployment could not replace it', function (string $commit, int $pullRequestId) {
    $application = sharedVariableTestApplication('railpack');
    unfinishedSharedVariableTestDeployment($application, ApplicationDeploymentStatus::FAILED, $commit, $pullRequestId);

    expect(redeploySharedVariableTestApplication($application))->toContain('Build step skipped.');
})->with([
    'other commit' => [str_repeat('b', 40), 0],
    'preview' => [str_repeat('a', 40), 7],
]);

/**
 * Deploys a new start command of a Railpack application as the versions before the fix of #13052 did: they counted the
 * change as "redeploy", kept the image, and recorded the command as deployed.
 */
function deployStartCommandWithoutBuild(Application $application, string $commit): void
{
    $application->update(['start_command' => 'node other.js']);
    $deployment = ApplicationDeploymentQueue::create([
        'application_id' => $application->id,
        'deployment_uuid' => 'sharedvariableoldversion',
        'server_id' => test()->server->id,
        'destination_id' => test()->destination->id,
        'commit' => $commit,
        'pull_request_id' => 0,
        'status' => ApplicationDeploymentStatus::FINISHED->value,
    ]);
    $application->markDeploymentConfigurationApplied($deployment);

    $snapshot = $deployment->refresh()->configuration_snapshot;
    $diff = $deployment->configuration_diff;
    foreach ($snapshot['sections']['runtime']['items'] as &$item) {
        $item['impact'] = 'redeploy';
    }
    foreach ($diff['changes'] as &$change) {
        $change['impact'] = 'redeploy';
    }
    $deployment->update(['configuration_snapshot' => $snapshot, 'configuration_diff' => $diff]);
}

it('builds the image one time when an older version deployed a new start command without a build', function () {
    $application = sharedVariableTestApplication('railpack');
    deployStartCommandWithoutBuild($application, str_repeat('a', 40));

    expect(redeploySharedVariableTestApplication($application))
        ->toContain('The image can have an outdated Start command. Rebuilding image.')
        ->not->toContain('Build step skipped.');

    ApplicationDeploymentQueue::where('deployment_uuid', 'sharedvariableredeploy01')->update(['deployment_uuid' => 'sharedvariablerebuilt001']);
    expect(redeploySharedVariableTestApplication($application))->toContain('Build step skipped.');
});

it('reuses the image when an older version deployed the new start command with another commit', function () {
    $application = sharedVariableTestApplication('railpack');
    deployStartCommandWithoutBuild($application, str_repeat('b', 40));

    expect(redeploySharedVariableTestApplication($application))->toContain('Build step skipped.');
});
