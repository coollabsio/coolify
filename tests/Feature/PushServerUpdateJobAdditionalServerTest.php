<?php

use App\Actions\Application\StopApplication;
use App\Actions\Application\StopApplicationPreview;
use App\Actions\Shared\ComplexStatusCheck;
use App\Jobs\PushServerUpdateJob;
use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Notifications\Application\RestartLimitReached;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

beforeEach(function () {
    Queue::fake();
    Notification::fake();
    InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.test']);

    $this->team = Team::factory()->create();
    $this->team->emailNotificationSettings()->update([
        'use_instance_email_settings' => true,
        'restart_limit_reached_email_notifications' => true,
    ]);
    [$this->primaryServer, $primaryDestination] = pushUpdateServerWithDestination($this->team);
    [$this->additionalServer, $additionalDestination] = pushUpdateServerWithDestination($this->team);

    $this->application = Application::factory()->create([
        'environment_id' => Project::factory()->create(['team_id' => $this->team->id])->environments()->firstOrFail()->id,
        'destination_id' => $primaryDestination->id,
        'destination_type' => $primaryDestination->getMorphClass(),
        'status' => 'running:healthy',
    ]);
    $this->application->forceFill(['max_restart_count' => 3])->save();
    $this->application->additional_networks()->attach($additionalDestination->id, [
        'server_id' => $this->additionalServer->id,
        'status' => 'running:healthy',
    ]);

    // Asks each server over SSH for the containers of the application.
    ComplexStatusCheck::shouldRun();
});

/**
 * @return array{0: Server, 1: StandaloneDocker}
 */
function pushUpdateServerWithDestination(Team $team): array
{
    $server = Server::factory()->create(['team_id' => $team->id]);
    $server->settings()->update(['is_reachable' => true, 'is_usable' => true]);

    return [$server, StandaloneDocker::where('server_id', $server->id)->firstOrFail()];
}

/**
 * A Sentinel push with one restarting container of the application, or of one of its previews.
 */
function pushRestartingApplicationContainer(Server $server, Application $application, int $restartCount, int $pullRequestId = 0): void
{
    (new PushServerUpdateJob($server, ['containers' => [[
        'name' => $application->uuid,
        'state' => 'restarting',
        'health_status' => 'unhealthy',
        'restart_count' => $restartCount,
        'labels' => [
            'coolify.managed' => 'true',
            'coolify.applicationUuid' => $application->uuid,
            'coolify.pullRequestId' => (string) $pullRequestId,
            'com.docker.compose.service' => $application->uuid,
        ],
    ]]]))->handle();
}

it('does not let an additional server set the status or restart count of the application', function () {
    pushRestartingApplicationContainer($this->additionalServer, $this->application, 999);

    $application = $this->application->fresh();
    expect($application->getRawOriginal('status'))->toBe('running:healthy')
        ->and($application->restart_count)->toBe(0)
        ->and($application->restart_limit_reached)->toBeFalse()
        ->and($application->container_present)->not->toBeTrue();
    StopApplication::assertNotPushed();
    Notification::assertNothingSent();
});

it('does not let an additional server change the previews of the application', function () {
    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 42,
        'pull_request_html_url' => 'https://github.com/example/repo/pull/42',
        'status' => 'running:healthy',
    ]);
    $preview->forceFill(['max_restart_count' => 3])->save();

    // Not reported: previews run on the primary server only.
    pushRestartingApplicationContainer($this->additionalServer, $this->application, 0);
    expect($preview->fresh()->status)->toBe('running:healthy');

    pushRestartingApplicationContainer($this->additionalServer, $this->application, 999, pullRequestId: 42);
    expect($preview->fresh()->status)->toBe('running:healthy')
        ->and($preview->fresh()->restart_limit_reached)->toBeFalse();
    StopApplicationPreview::assertNotPushed();
    Notification::assertNothingSent();
});

it('still enforces the restart limit when the primary server reports the restarts', function () {
    pushRestartingApplicationContainer($this->primaryServer, $this->application, 3);

    expect($this->application->fresh()->restart_limit_reached)->toBeTrue();
    StopApplication::assertPushed(1);
    Notification::assertSentToTimes($this->team, RestartLimitReached::class, 1);
});
