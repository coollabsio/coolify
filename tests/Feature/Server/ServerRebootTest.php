<?php

use App\Actions\Server\CheckUpdates;
use App\Actions\Server\RebootServer;
use App\Events\ServerPatchCheckFinished;
use App\Jobs\CheckServerAfterRebootJob;
use App\Jobs\ScanHostPackagesJob;
use App\Livewire\Server\Index;
use App\Livewire\Server\Security\HostVulnerabilities;
use App\Livewire\Server\Security\Patches;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\Factory;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Once;
use Livewire\Livewire;

uses(RefreshDatabase::class);

const REBOOT_TEST_OLD_BOOT = '11111111-1111-4111-8111-111111111111';
const REBOOT_TEST_NEW_BOOT = '22222222-2222-4222-8222-222222222222';

beforeEach(function () {
    $this->freezeSecond();
    Server::flushIdentityMap();
    Storage::fake('ssh-keys');
    Storage::fake('ssh-mux');
    $this->withoutVite();
    config(['constants.ssh.mux_enabled' => false, 'constants.ssh.max_retries' => 1]);
    InstanceSettings::forceCreate(['id' => 0]);
    Queue::fake();
    Event::fake([ServerPatchCheckFinished::class]);

    $this->team = Team::factory()->create();
    $this->admin = User::factory()->create();
    $this->team->members()->attach($this->admin, ['role' => 'admin']);
    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $this->server->settings->forceFill([
        'is_reachable' => true,
        'is_usable' => true,
        'is_image_scan_enabled' => true,
        'patch_check_result' => rebootTestResult(true),
        'patch_checked_at' => now(),
    ])->saveQuietly();
    $this->actingAs($this->admin);
    session(['currentTeam' => $this->team]);
});

function rebootTestResult(bool $rebootRequired): array
{
    return ['osId' => 'ubuntu', 'package_manager' => 'apt', 'total_updates' => 0, 'updates' => [], 'reboot_required' => $rebootRequired];
}

/**
 * A server that reports $bootId, or that refuses SSH connections when $bootId is null.
 */
function rebootTestServer(?string $bootId, bool $dockerRuns = true): void
{
    // Process::fake() adds to the earlier fakes, and the first match wins.
    Process::swap(new Factory);
    if ($bootId === null) {
        fakeRemoteProcesses(['*' => Process::result(errorOutput: 'ssh: connect to host: Connection refused', exitCode: 255)]);

        return;
    }
    fakeRemoteProcesses([
        '*REBOOT_SCHEDULED*' => Process::result("REBOOT_SCHEDULED {$bootId}"),
        '*/proc/sys/kernel/random/boot_id*' => Process::result($bootId),
        '*docker version*' => $dockerRuns
            ? Process::result(json_encode(['Server' => ['Version' => '28.0.0']]))
            : Process::result(errorOutput: 'Cannot connect to the Docker daemon', exitCode: 1),
    ]);
}

function rebootTestStart(Server $server): CheckServerAfterRebootJob
{
    rebootTestServer(REBOOT_TEST_OLD_BOOT);
    RebootServer::run($server->fresh());

    return Queue::pushed(CheckServerAfterRebootJob::class)->last();
}

function rebootTestRunJob(CheckServerAfterRebootJob $job): CheckServerAfterRebootJob
{
    $job = (clone $job)->withFakeQueueInteractions();
    $job->handle();

    return $job;
}

it('refuses a second reboot while the first one runs', function () {
    rebootTestStart($this->server);

    expect(RebootServer::isRebooting($this->server))->toBeTrue()
        ->and(fn () => RebootServer::run($this->server->fresh()))->toThrow(RuntimeException::class, 'already rebooting');
    Queue::assertPushed(CheckServerAfterRebootJob::class, 1);
});

it('allows a new try when the reboot could not start', function () {
    rebootTestServer(null);
    expect(fn () => RebootServer::run($this->server->fresh()))->toThrow(RuntimeException::class);

    expect(RebootServer::isRebooting($this->server))->toBeFalse();
    Queue::assertNothingPushed();
});

it('waits while the server is not back', function (?string $bootId, bool $dockerRuns) {
    $job = rebootTestStart($this->server);
    CheckUpdates::shouldRun()->never();
    rebootTestServer($bootId, $dockerRuns);

    rebootTestRunJob($job)->assertReleased();

    expect(RebootServer::isRebooting($this->server))->toBeTrue()
        ->and($this->server->settings->fresh()->patch_check_error)->toBeNull();
})->with([
    'still shutting down' => [REBOOT_TEST_OLD_BOOT, true],
    'not reachable' => [null, true],
    'Docker is not started yet' => [REBOOT_TEST_NEW_BOOT, false],
]);

it('checks the updates and scans the packages again when the server is back, also after it was marked unreachable', function () {
    $job = rebootTestStart($this->server);
    $this->server->settings->forceFill(['is_reachable' => false, 'is_usable' => false])->saveQuietly();
    CheckUpdates::shouldRun()->once()->andReturn(rebootTestResult(false));
    rebootTestServer(REBOOT_TEST_NEW_BOOT);

    rebootTestRunJob($job)->assertNotReleased();

    $settings = $this->server->settings->fresh();
    expect(RebootServer::isRebooting($this->server))->toBeFalse()
        ->and($settings->is_reachable)->toBeTruthy()
        ->and($settings->patch_check_result['reboot_required'])->toBeFalse();
    Queue::assertPushed(ScanHostPackagesJob::class, 1);
    Event::assertDispatched(ServerPatchCheckFinished::class);
});

it('does not scan the packages after the reboot when image scanning is off', function () {
    $job = rebootTestStart($this->server);
    $this->server->settings->forceFill(['is_image_scan_enabled' => false])->saveQuietly();
    CheckUpdates::shouldRun()->once()->andReturn(rebootTestResult(false));
    rebootTestServer(REBOOT_TEST_NEW_BOOT);

    rebootTestRunJob($job);

    Queue::assertNotPushed(ScanHostPackagesJob::class);
});

it('stops waiting and saves the error when the server does not come back', function () {
    $job = rebootTestStart($this->server);
    $this->server->settings->forceFill(['is_reachable' => false])->saveQuietly();
    rebootTestServer(null);
    $this->travel(CheckServerAfterRebootJob::MAX_WAIT_SECONDS)->seconds();

    rebootTestRunJob($job)->assertNotReleased();

    expect(RebootServer::isRebooting($this->server))->toBeFalse()
        ->and($this->server->settings->fresh()->patch_check_error)->toBe('Server is not reachable or not ready.');
    Queue::assertNotPushed(ScanHostPackagesJob::class);
});

it('ignores the check of an earlier reboot', function () {
    $oldJob = rebootTestStart($this->server);
    $this->travel(2)->hours();
    rebootTestServer(REBOOT_TEST_NEW_BOOT);
    RebootServer::run($this->server->fresh());
    CheckUpdates::shouldRun()->never();

    rebootTestRunJob($oldJob)->assertNotReleased();

    expect(RebootServer::isRebooting($this->server))->toBeTrue();
});

it('shows the reboot at once and after a reload, and hides the reboot action', function (string $component) {
    rebootTestServer(REBOOT_TEST_OLD_BOOT);

    Livewire::test($component, ['server_uuid' => $this->server->uuid])
        ->assertSee('Reboot server')
        ->call('rebootServer')
        ->assertDispatched('success')
        ->assertSee('Server is rebooting')
        ->assertDontSee('Reboot server');

    // A connection check can mark the server as unreachable during the reboot.
    $this->server->settings->forceFill(['is_reachable' => false])->saveQuietly();
    Server::flushIdentityMap();
    Livewire::test($component, ['server_uuid' => $this->server->uuid])
        ->assertSee('Server is rebooting')
        ->assertDontSee('Coolify cannot reach')
        ->call('rebootServer')
        ->assertNotDispatched('success');
    Queue::assertPushed(CheckServerAfterRebootJob::class, 1);
})->with([
    'patching page' => [Patches::class],
    'vulnerabilities page' => [HostVulnerabilities::class],
]);

it('shows the reboot in the server list until the check after the reboot ends', function () {
    $job = rebootTestStart($this->server);
    $list = Livewire::test(Index::class)->assertSee('Rebooting')->assertDontSee('Reboot required');

    CheckUpdates::shouldRun()->once()->andReturn(rebootTestResult(false));
    rebootTestServer(REBOOT_TEST_NEW_BOOT);
    rebootTestRunJob($job);

    // `once()` keeps the servers for one request.
    Once::flush();
    Server::flushIdentityMap();
    $list->call('loadServers')->assertDontSee('Rebooting')->assertDontSee('Reboot required');
});
