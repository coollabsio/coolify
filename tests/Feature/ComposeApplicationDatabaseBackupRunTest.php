<?php

use App\Actions\Docker\GetContainersStatus;
use App\Events\BackupCreated;
use App\Jobs\DatabaseBackupJob;
use App\Jobs\PushServerUpdateJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\Server;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Storage;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Storage::fake('ssh-keys');
    Storage::fake('ssh-mux');
    Event::fake([BackupCreated::class]);
    Notification::fake();
    config(['constants.ssh.mux_enabled' => false]);
    InstanceSettings::forceCreate(['id' => 0]);

    $this->team = Team::factory()->create();
    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $this->server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->application = Application::factory()->create([
        'name' => 'Shop',
        'build_pack' => 'dockercompose',
        'environment_id' => Environment::factory()->create(['project_id' => $project->id])->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $this->database = ServiceDatabase::create([
        'application_id' => $this->application->id,
        'name' => 'db',
        'image' => 'postgres:16',
        'status' => 'running:healthy',
    ]);
    $this->backup = new ScheduledDatabaseBackup;
    $this->backup->forceFill([
        'enabled' => true,
        'save_s3' => false,
        'frequency' => 'daily',
        'database_id' => $this->database->id,
        'database_type' => $this->database->getMorphClass(),
        'team_id' => $this->team->id,
    ])->save();
});

/**
 * Runs the backup of the Compose database. Docker reports the given running container of the
 * Compose service `db`, and returns the commands that the job sent to the server.
 *
 * @return Collection<int, string>
 */
function runComposeDatabaseBackup(ScheduledDatabaseBackup $backup, string $runningContainer, ?Collection $commands = null): Collection
{
    $commands ??= collect();
    Process::fake(function ($process) use ($commands, $runningContainer) {
        // Undo the quoting of the sh -c wrapper, so the assertions read the command as written.
        $script = str_replace("'\\''", "'", remoteProcessScript($process));
        $commands->push($script);

        return Process::result(output: match (true) {
            str_contains($script, 'docker ps') && str_contains($script, 'label=com.docker.compose.service=db') => $runningContainer,
            str_contains($script, 'du -b') => '128',
            str_contains($script, ' env') => "POSTGRES_USER=shop\nPOSTGRES_DB=shop\nPOSTGRES_PASSWORD=secret",
            default => '',
        });
    });

    (new DatabaseBackupJob($backup->fresh()))->handle();

    return $commands;
}

it('dumps the database from the running container of the Compose service', function () {
    $container = "db-{$this->application->uuid}-104512123456";

    $commands = runComposeDatabaseBackup($this->backup, $container."\n");

    $dump = $commands->first(fn (string $command) => str_contains($command, 'pg_dump'));
    expect($dump)->toContain("'{$container}' pg_dump --format=custom --username 'shop' 'shop' > ")
        ->toContain('/databases/'.str($this->team->name)->slug()."-{$this->team->id}/shop-db-{$this->application->uuid}/pg-dump-shop-")
        ->and($commands->first(fn (string $command) => str_contains($command, 'docker ps')))
        ->toContain("label=coolify.applicationUuid={$this->application->uuid}")
        ->toContain('label=coolify.pullRequestId=0')
        ->toContain('label=com.docker.compose.service=db')
        ->and(ScheduledDatabaseBackupExecution::query()->sole()->status)->toBe('success');
});

it('fails the run when no container of the Compose service runs', function () {
    $commands = collect();

    expect(fn () => runComposeDatabaseBackup($this->backup, '', $commands))
        ->toThrow(Exception::class, 'No running container of the Compose service db found on the server.')
        ->and($commands->contains(fn (string $command) => str_contains($command, 'docker ps')))->toBeTrue()
        ->and($commands->contains(fn (string $command) => str_contains($command, 'docker exec')))->toBeFalse();
});

it('ends the container lookup at the backup timeout and does not retry it', function () {
    $this->backup->update(['timeout' => 60]);
    $lookups = collect();
    Process::fake(function ($process) use ($lookups) {
        if (str_contains(remoteProcessScript($process), 'docker ps')) {
            $lookups->push($process->timeout);

            return Process::result(errorOutput: 'Connection timed out', exitCode: 255);
        }

        return Process::result();
    });

    expect(fn () => (new DatabaseBackupJob($this->backup->fresh()))->handle())->toThrow(RuntimeException::class)
        ->and($lookups)->toHaveCount(1)
        ->and($lookups->first())->toBeLessThanOrEqual(60)->toBeGreaterThan(0);
});

it('skips the backup while a deployment of the application is queued or in progress', function (string $status) {
    ApplicationDeploymentQueue::create([
        'application_id' => (string) $this->application->id,
        'deployment_uuid' => 'deploy-1',
        'pull_request_id' => 0,
        'status' => $status,
    ]);

    $commands = runComposeDatabaseBackup($this->backup, "db-{$this->application->uuid}-104512123456\n");

    $execution = ScheduledDatabaseBackupExecution::query()->sole();
    expect($execution->status)->toBe('failed')
        ->and($execution->message)->toStartWith('Skipped: a deployment of the application')
        ->and($commands->contains(fn (string $command) => str_contains($command, 'docker exec')))->toBeFalse();
})->with(['queued', 'in_progress']);

it('backs up while only a pull request deployment or a finished deployment exists', function () {
    ApplicationDeploymentQueue::create(['application_id' => (string) $this->application->id, 'deployment_uuid' => 'pr-1', 'pull_request_id' => 7, 'status' => 'in_progress']);
    ApplicationDeploymentQueue::create(['application_id' => (string) $this->application->id, 'deployment_uuid' => 'done-1', 'pull_request_id' => 0, 'status' => 'finished']);

    runComposeDatabaseBackup($this->backup, "db-{$this->application->uuid}-104512123456\n");

    expect(ScheduledDatabaseBackupExecution::query()->sole()->status)->toBe('success');
});

it('sets the database status from the application container of the same Compose service', function () {
    $this->database->update(['status' => 'exited']);
    $removed = ServiceDatabase::create(['application_id' => $this->application->id, 'name' => 'old-db', 'image' => 'mysql:8', 'status' => 'running:healthy']);
    $container = fn (string $service) => [
        'Name' => "/{$service}-{$this->application->uuid}-104512123456",
        'State' => ['Status' => 'running', 'Health' => ['Status' => 'healthy']],
        'RestartCount' => 0,
        'Config' => ['Labels' => [
            'coolify.managed' => 'true',
            'coolify.applicationUuid' => $this->application->uuid,
            'coolify.pullRequestId' => '0',
            'com.docker.compose.service' => $service,
        ]],
    ];

    GetContainersStatus::run($this->server->fresh(), collect([$container('web'), $container('db')]), collect());

    expect($this->database->fresh()->status)->toBe('running:healthy')
        ->and($removed->fresh()->status)->toBe('exited');
});

it('sets the database status from a Sentinel push of the application container', function () {
    $this->database->update(['status' => 'exited']);
    $sentinelContainer = fn (string $service, string $state) => [
        'name' => "{$service}-{$this->application->uuid}-104512123456",
        'state' => $state,
        'health_status' => 'healthy',
        'labels' => [
            'coolify.managed' => 'true',
            'coolify.applicationUuid' => $this->application->uuid,
            'coolify.pullRequestId' => '0',
            'com.docker.compose.service' => $service,
        ],
    ];

    (new PushServerUpdateJob($this->server, ['containers' => [$sentinelContainer('web', 'running'), $sentinelContainer('db', 'running')]]))->handle();
    expect($this->database->fresh()->status)->toBe('running:healthy');

    (new PushServerUpdateJob($this->server, ['containers' => [$sentinelContainer('web', 'running'), $sentinelContainer('db', 'exited')]]))->handle();
    expect($this->database->fresh()->status)->toBe('exited');
});

it('sets the database status to running when only a later replica of the Compose service runs', function () {
    $this->database->update(['status' => 'exited']);
    $labels = fn (string $number) => [
        'coolify.managed' => 'true',
        'coolify.applicationUuid' => $this->application->uuid,
        'coolify.pullRequestId' => '0',
        'com.docker.compose.service' => 'db',
        'com.docker.compose.container-number' => $number,
    ];
    $dockerContainer = fn (string $number, string $state) => [
        'Name' => "/db-{$this->application->uuid}-{$number}",
        'State' => ['Status' => $state, 'Health' => ['Status' => 'healthy']],
        'RestartCount' => 0,
        'Config' => ['Labels' => $labels($number)],
    ];
    $sentinelContainer = fn (string $number, string $state) => [
        'name' => "db-{$this->application->uuid}-{$number}",
        'state' => $state,
        'health_status' => 'healthy',
        'labels' => $labels($number),
    ];

    GetContainersStatus::run($this->server->fresh(), collect([$dockerContainer('2', 'running')]), collect());
    expect($this->database->fresh()->status)->toBe('running:healthy');

    $this->database->update(['status' => 'exited']);
    (new PushServerUpdateJob($this->server, ['containers' => [$sentinelContainer('2', 'running')]]))->handle();
    expect($this->database->fresh()->status)->toBe('running:healthy');

    (new PushServerUpdateJob($this->server, ['containers' => [$sentinelContainer('1', 'exited'), $sentinelContainer('2', 'running')]]))->handle();
    expect($this->database->fresh()->status)->toBe('running:healthy');

    (new PushServerUpdateJob($this->server, ['containers' => [$sentinelContainer('2', 'exited')]]))->handle();
    expect($this->database->fresh()->status)->toStartWith('exited');
});
