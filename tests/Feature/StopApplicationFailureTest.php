<?php

use App\Actions\Application\StopApplication;
use App\Actions\Database\StopDatabase;
use App\Actions\Service\StopService;
use App\Events\ApplicationStopFailed;
use App\Events\ServiceStatusChanged;
use App\Livewire\Project\Application\Heading;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Contracts\Process\ProcessResult;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Facades\Process;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Bus::fake();
    Event::fake([ServiceStatusChanged::class, ApplicationStopFailed::class]);
    InstanceSettings::forceCreate(['id' => 0]);
    config([
        'app.maintenance.store' => 'array',
        'constants.ssh.mux_enabled' => false,
    ]);

    $this->team = Team::factory()->create();
    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $this->server->settings->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'docker_version' => '28.0.0']);
    $destination = StandaloneDocker::query()->where('server_id', $this->server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);

    $this->application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'status' => 'running:healthy',
    ]);
});

/**
 * `docker ps` finds one running container; the stop commands give the result in $stopResult.
 */
function fakeRunningContainerWithStopResult(ProcessResult $stopResult): void
{
    Process::fake(function ($process) use ($stopResult) {
        if (str_contains(remoteProcessScript($process), 'docker ps -a --filter')) {
            return Process::result(output: json_encode(['Names' => 'app-container', 'Labels' => '', 'State' => 'running']));
        }

        return str_contains(remoteProcessScript($process), 'docker stop') ? $stopResult : Process::result(output: '');
    });
}

test('a stop that the server rejects keeps the status and reports the error', function () {
    fakeRunningContainerWithStopResult(Process::result(errorOutput: 'Error response from daemon: cannot stop container', exitCode: 1));

    $result = StopApplication::run($this->application, dockerCleanup: false);

    expect($result)->toContain('cannot stop container')
        ->and($this->application->fresh()->status)->toBe('running:healthy');
    Event::assertDispatched(ApplicationStopFailed::class, fn (ApplicationStopFailed $event) => $event->teamId === $this->team->id
        && $event->applicationUuid === $this->application->uuid
        && str_contains($event->message, 'cannot stop container'));
    Event::assertNotDispatched(ServiceStatusChanged::class);
});

test('a stop on a server that is not functional reports the error', function () {
    $this->server->settings->update(['is_reachable' => false]);
    Process::fake();

    StopApplication::run($this->application->fresh(), dockerCleanup: false);

    expect($this->application->fresh()->status)->toBe('running:healthy');
    Event::assertDispatched(ApplicationStopFailed::class, fn (ApplicationStopFailed $event) => str_contains($event->message, 'is not functional'));
    Process::assertNothingRan();
});

test('a successful stop marks the application exited and reports no error', function () {
    fakeRunningContainerWithStopResult(Process::result(output: 'app-container'));

    expect(StopApplication::run($this->application, dockerCleanup: false))->toBeNull()
        ->and($this->application->fresh()->status)->toStartWith('exited');
    Event::assertNotDispatched(ApplicationStopFailed::class);
    Event::assertDispatched(ServiceStatusChanged::class);
});

test('the application heading shows a stop failure only for its own application', function () {
    $user = User::factory()->create();
    $user->teams()->attach($this->team, ['role' => 'admin']);
    $this->actingAs($user);
    session(['currentTeam' => $this->team]);

    Livewire::test(Heading::class, ['application' => $this->application])
        ->call('stopFailed', ['applicationUuid' => 'another-application', 'message' => 'Server is down.'])
        ->assertNotDispatched('error')
        ->call('stopFailed', ['applicationUuid' => $this->application->uuid, 'message' => 'Server is down.'])
        ->assertDispatched('error', 'Failed to stop the application.', 'Server is down.');
});

/**
 * A running database or a service with one running part on the server of the test.
 *
 * @return array{0: StandalonePostgresql|Service, 1: Closure(): string} the resource and a reader of its status
 */
function createRunningStopTarget(object $test, string $type): array
{
    if ($type === 'database') {
        $database = StandalonePostgresql::create([
            'name' => 'stop-pg',
            'image' => 'postgres:16-alpine',
            'postgres_user' => 'postgres',
            'postgres_password' => 'password',
            'postgres_db' => 'postgres',
            'status' => 'running:healthy',
            'environment_id' => $test->application->environment_id,
            'destination_id' => $test->application->destination_id,
            'destination_type' => $test->application->destination_type,
        ]);

        return [$database, fn (): string => $database->fresh()->status];
    }

    $service = Service::factory()->create([
        'environment_id' => $test->application->environment_id,
        'server_id' => $test->server->id,
        'destination_id' => $test->application->destination_id,
        'destination_type' => $test->application->destination_type,
    ]);
    $part = ServiceApplication::create(['service_id' => $service->id, 'name' => 'web', 'image' => 'nginx:alpine', 'status' => 'running:healthy']);

    return [$service, fn (): string => $part->fresh()->status];
}

function stopTarget(StandalonePostgresql|Service $resource): ?string
{
    return $resource instanceof Service
        ? StopService::run($resource, dockerCleanup: false)
        : StopDatabase::run($resource, dockerCleanup: false);
}

test('a database or service stop that the server rejects keeps the status and reports the error', function (string $type) {
    [$resource, $status] = createRunningStopTarget($this, $type);
    Process::fake(fn ($process) => str_contains(remoteProcessScript($process), 'docker stop')
        ? Process::result(errorOutput: 'ssh: connect to host 10.0.0.1 port 22: Connection refused', exitCode: 255)
        : Process::result(output: ''));

    $result = stopTarget($resource);

    expect($result)->toContain('Connection refused')
        ->and($status())->toBe('running:healthy');
})->with(['database', 'service']);

test('a database or service whose container was never created counts as stopped', function (string $type) {
    [$resource, $status] = createRunningStopTarget($this, $type);
    // The stop scripts run in bash with a `docker` that fails like for a container that was never created.
    $stubDirectory = sys_get_temp_dir().'/coolify-stop-test-'.uniqid();
    mkdir($stubDirectory);
    file_put_contents("{$stubDirectory}/docker", "#!/bin/sh\necho \"Error response from daemon: No such container: missing\" >&2\nexit 1\n");
    chmod("{$stubDirectory}/docker", 0755);
    Process::fake(function ($process) use ($stubDirectory) {
        // The commands go to the server on stdin, where `bash -se` runs them; run only them, not the SSH command.
        $script = (string) $process->input;
        if (! str_contains($script, 'docker stop') && ! str_contains($script, 'docker rm')) {
            return Process::result(output: '');
        }
        exec('PATH='.escapeshellarg($stubDirectory).':"$PATH" bash -e -c '.escapeshellarg($script).' 2>&1', $output, $exitCode);

        return Process::result(output: implode("\n", $output), exitCode: $exitCode);
    });

    try {
        $result = stopTarget($resource);
    } finally {
        unlink("{$stubDirectory}/docker");
        rmdir($stubDirectory);
    }

    expect($result)->toBeNull()
        ->and($status())->toStartWith('exited');
})->with(['database', 'service']);

test('a database or service whose containers stopped but could not be removed is exited and reports the error', function (string $type) {
    [$resource, $status] = createRunningStopTarget($this, $type);
    Process::fake(fn ($process) => str_contains(remoteProcessScript($process), 'docker rm')
        ? Process::result(errorOutput: 'Error response from daemon: removal of container is already in progress', exitCode: 1)
        : Process::result(output: ''));

    $result = stopTarget($resource);

    expect($result)->toContain('removal of container is already in progress')
        ->and($status())->toStartWith('exited');
})->with(['database', 'service']);
