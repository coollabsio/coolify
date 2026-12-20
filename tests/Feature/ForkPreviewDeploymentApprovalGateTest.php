<?php

use App\Enums\ApplicationDeploymentStatus;
use App\Exceptions\DeploymentException;
use App\Jobs\ApplicationDeploymentJob;
use App\Jobs\ApplicationPullRequestUpdateJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Notifications\Application\PreviewApprovalRequired;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

const FORK_GATE_COMMIT = 'abcdef1234567890abcdef1234567890abcdef12';
const FORK_GATE_OLD_COMMIT = '1111111111111111111111111111111111111111';

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    Notification::fake();
    Queue::fake([ApplicationPullRequestUpdateJob::class]);
});

/**
 * A queued deployment of pull request 7 on a reachable server. The server answers the commit check of the
 * deployment with $checkedOutCommit.
 *
 * @param  array<string, mixed>  $preview
 * @param  array<string, mixed>  $settings
 * @return array{0: ApplicationDeploymentJob, 1: ApplicationPreview, 2: ApplicationDeploymentQueue, 3: Team}
 */
function forkGateJob(array $preview, array $settings = [], string $checkedOutCommit = FORK_GATE_COMMIT): array
{
    $team = Team::factory()->create();
    $team->emailNotificationSettings->update(['smtp_enabled' => true, 'deployment_failure_email_notifications' => true]);
    $server = Server::factory()->create(['team_id' => $team->id, 'private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id]);
    $server->settings->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockercompose',
    ]);
    $application->settings()->update($settings + [
        'is_preview_deployments_enabled' => true,
        'is_pr_deployments_public_enabled' => true,
        'is_preserve_repository_enabled' => true,
    ]);

    $previewModel = ApplicationPreview::create(['application_id' => $application->id, 'pull_request_id' => 7, 'pull_request_html_url' => 'https://github.com/acme/app/pull/7']);
    $previewModel->forceFill($preview)->save();

    $queue = ApplicationDeploymentQueue::create([
        'application_id' => (string) $application->id,
        'deployment_uuid' => 'fork-gate-deployment',
        'pull_request_id' => 7,
        'commit' => 'HEAD',
        'status' => ApplicationDeploymentStatus::QUEUED->value,
        'server_id' => $server->id,
        'destination_id' => $destination->id,
    ]);

    forkGateCommands()->exchangeArray([]);
    fakeRemoteProcesses(['*' => function (PendingProcess $process) use ($checkedOutCommit) {
        $script = remoteProcessScript($process);
        forkGateCommands()->append($script);

        return Process::result(str_contains($script, 'rev-parse HEAD') ? $checkedOutCommit."\n" : '');
    }]);

    return [new ApplicationDeploymentJob($queue->id), $previewModel, $queue, $team];
}

/**
 * Runs the deployment. A deployment that passes the gate continues against the fake server and can fail later;
 * the tests check only the gate, so that error is returned instead of thrown.
 */
function runForkGate(ApplicationDeploymentJob $job): ?Throwable
{
    try {
        $job->handle();
    } catch (Throwable $e) {
        return $e;
    }

    return null;
}

/**
 * The scripts that the deployment sent to the server.
 *
 * @return ArrayObject<int, string>
 */
function forkGateCommands(): ArrayObject
{
    static $commands = new ArrayObject;

    return $commands;
}

function forkGateCheckedTheCommit(): bool
{
    return collect(forkGateCommands()->getArrayCopy())->contains(fn (string $command) => str_contains($command, 'rev-parse HEAD'));
}

function forkGateWaitsForApproval(ApplicationDeploymentQueue $queue): bool
{
    return $queue->fresh()->status === ApplicationDeploymentStatus::CANCELLED_BY_USER->value;
}

it('stops an unapproved fork commit, marks it as waiting, and notifies the team', function () {
    [$job, $preview, $queue, $team] = forkGateJob(['is_fork_pull_request' => true]);

    expect(runForkGate($job))->toBeNull();

    expect(forkGateWaitsForApproval($queue))->toBeTrue()
        ->and($preview->fresh()->pending_approval_commit)->toBe(FORK_GATE_COMMIT)
        ->and($preview->fresh()->approvalStatus())->toBe('waiting_for_approval')
        ->and($queue->fresh()->commit)->toBe(FORK_GATE_COMMIT)
        ->and($queue->fresh()->finished_at)->not->toBeNull();
    Notification::assertSentTo($team, PreviewApprovalRequired::class, fn (PreviewApprovalRequired $notification) => $notification->commit === FORK_GATE_COMMIT);
});

it('deploys the fork commit that an admin approved', function () {
    [$job, $preview, $queue] = forkGateJob(['is_fork_pull_request' => true, 'approved_commit' => FORK_GATE_COMMIT]);

    runForkGate($job);

    expect(forkGateWaitsForApproval($queue))->toBeFalse()
        ->and($preview->fresh()->pending_approval_commit)->toBeNull();
    Notification::assertNotSentTo($preview->application->team(), PreviewApprovalRequired::class);
});

it('needs a new approval when a push changes the commit after an approval', function () {
    [$job, $preview, $queue] = forkGateJob(['is_fork_pull_request' => true, 'approved_commit' => FORK_GATE_OLD_COMMIT]);

    runForkGate($job);

    expect(forkGateWaitsForApproval($queue))->toBeTrue()
        ->and($preview->fresh()->pending_approval_commit)->toBe(FORK_GATE_COMMIT)
        ->and($preview->fresh()->approved_commit)->toBe(FORK_GATE_OLD_COMMIT);
});

it('needs an approval when the origin of the pull request is unknown', function () {
    [$job, $preview, $queue] = forkGateJob(['is_fork_pull_request' => null]);

    runForkGate($job);

    expect(forkGateWaitsForApproval($queue))->toBeTrue()
        ->and($preview->fresh()->pending_approval_commit)->toBe(FORK_GATE_COMMIT)
        ->and($queue->fresh()->logs)->toContain('unknown origin');
});

it('does not check pull requests from the same repository', function () {
    [$job, $preview, $queue] = forkGateJob(['is_fork_pull_request' => false]);

    runForkGate($job);

    expect(forkGateCheckedTheCommit())->toBeFalse()
        ->and(forkGateWaitsForApproval($queue))->toBeFalse()
        ->and($preview->fresh()->pending_approval_commit)->toBeNull();
});

it('deploys fork commits without approval when the admin turned the approval off', function () {
    [$job, $preview, $queue] = forkGateJob(['is_fork_pull_request' => true], ['is_pr_deployments_public_approval_required' => false]);

    runForkGate($job);

    expect(forkGateCheckedTheCommit())->toBeTrue()
        ->and(forkGateWaitsForApproval($queue))->toBeFalse()
        ->and($preview->fresh()->pending_approval_commit)->toBeNull();
});

it('does not report a saved commit as waiting after the admin turned the approval off', function () {
    [, $preview] = forkGateJob(['is_fork_pull_request' => true, 'pending_approval_commit' => FORK_GATE_COMMIT]);

    expect($preview->fresh()->approvalStatus())->toBe('waiting_for_approval');

    $preview->application->settings->update(['is_pr_deployments_public_approval_required' => false]);

    expect($preview->fresh()->isWaitingForApproval())->toBeFalse()
        ->and($preview->fresh()->approvalStatus())->toBeNull();
});

it('does not log an approval for a new commit when the approval is off', function () {
    [$job, $preview, $queue] = forkGateJob(
        ['is_fork_pull_request' => true, 'approved_commit' => FORK_GATE_OLD_COMMIT],
        ['is_pr_deployments_public_approval_required' => false],
    );

    runForkGate($job);

    expect($preview->fresh()->pending_approval_commit)->toBeNull()
        ->and((string) $queue->fresh()->logs)->not->toContain('An admin approved commit');
});

it('logs the approval of the approved fork commit', function () {
    [$job, , $queue] = forkGateJob(['is_fork_pull_request' => true, 'approved_commit' => FORK_GATE_COMMIT]);

    runForkGate($job);

    expect((string) $queue->fresh()->logs)->toContain('An admin approved commit '.FORK_GATE_COMMIT);
});

it('still needs an approval for a fork preview when public previews are off', function () {
    [$job, , $queue] = forkGateJob(['is_fork_pull_request' => true], [
        'is_pr_deployments_public_enabled' => false,
        'is_pr_deployments_public_approval_required' => false,
    ]);

    runForkGate($job);

    expect(forkGateWaitsForApproval($queue))->toBeTrue();
});

it('fails when the checked out commit cannot be read', function () {
    [$job, $preview, $queue] = forkGateJob(['is_fork_pull_request' => true], [], 'fatal: not a git repository');

    $error = runForkGate($job);

    expect($error)->toBeInstanceOf(DeploymentException::class)
        ->and($error->getMessage())->toContain('cannot read the commit')
        ->and(forkGateWaitsForApproval($queue))->toBeFalse()
        ->and($preview->fresh()->pending_approval_commit)->toBeNull();
});

it('requires approval by default for applications that already deploy public pull requests', function () {
    [, $preview] = forkGateJob(['is_fork_pull_request' => true]);

    expect($preview->application->settings->is_pr_deployments_public_approval_required)->toBeTrue()
        ->and($preview->forkCommitNeedsApproval(FORK_GATE_COMMIT))->toBeTrue();
});

it('skips the queued approval request when the commit is no longer pending at delivery', function () {
    [, $preview, , $team] = forkGateJob(['is_fork_pull_request' => true]);
    $preview->markWaitingForApproval(FORK_GATE_COMMIT);
    $notification = new PreviewApprovalRequired($preview->application, $preview, 'fork-gate-deployment');

    expect($notification->shouldSend($team, 'mail'))->toBeTrue();

    $preview->markWaitingForApproval(FORK_GATE_OLD_COMMIT);
    expect($notification->shouldSend($team, 'mail'))->toBeFalse();

    $preview->approveCommit(FORK_GATE_OLD_COMMIT);
    expect($notification->shouldSend($team, 'mail'))->toBeFalse();
});

it('stops the worker at an unapproved fork commit without a build or a configuration copy', function () {
    [$job, , $queue, $team] = forkGateJob(['is_fork_pull_request' => true]);

    runForkGate($job);

    $commands = collect(forkGateCommands()->getArrayCopy());
    expect($queue->fresh()->status)->toBe(ApplicationDeploymentStatus::CANCELLED_BY_USER->value)
        ->and($queue->fresh()->commit)->toBe(FORK_GATE_COMMIT)
        ->and($commands->contains(fn (string $command) => str_contains($command, 'docker stop') && str_contains($command, 'fork-gate-deployment')))->toBeTrue()
        ->and($commands->contains(fn (string $command) => str_contains($command, 'docker cp') || (str_contains($command, 'compose') && str_contains($command, ' build'))))->toBeFalse();
    Notification::assertSentTo($team, PreviewApprovalRequired::class);
});
