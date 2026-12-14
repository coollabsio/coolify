<?php

use App\Jobs\ScheduledJobManager;
use App\Jobs\ScheduledTaskJob;
use App\Jobs\VolumeBackupJob;
use App\Jobs\VolumeBackupRecoveryJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledTask;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

// Stands for content of any size. The dispatcher loads 100 schedules at a time, so it must not read this content.
const BULK_LOAD_CONTENT = 'CONTENT-OF-ANY-SIZE';

// Due on 1 January only. The dispatcher loads schedules before it knows whether they are due.
const BULK_LOAD_NOT_DUE = '0 0 1 1 *';

beforeEach(function () {
    Server::flushIdentityMap();
    Cache::flush();
    config(['constants.coolify.self_hosted' => true]);
    InstanceSettings::forceCreate(['id' => 0, 'instance_timezone' => 'UTC']);
    Carbon::setTestNow(Carbon::create(2026, 12, 2, 12, 0, 0, 'UTC'));
    Queue::fake();

    $this->team = Team::factory()->create();
    $server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $server->settings->forceFill(['is_reachable' => true, 'is_usable' => true, 'server_timezone' => 'UTC'])->saveQuietly();
    $this->destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $this->environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $this->team->id])->id]);
});

afterEach(function () {
    Carbon::setTestNow();
});

function createBulkLoadApplication(): Application
{
    return Application::factory()->create([
        'environment_id' => test()->environment->id,
        'destination_id' => test()->destination->id,
        'destination_type' => StandaloneDocker::class,
        'status' => 'running:healthy',
        'dockerfile' => BULK_LOAD_CONTENT,
        'custom_labels' => BULK_LOAD_CONTENT,
    ]);
}

function createBulkLoadServiceApplication(): ServiceApplication
{
    $service = Service::factory()->create([
        'environment_id' => test()->environment->id,
        'server_id' => test()->destination->server_id,
        'destination_id' => test()->destination->id,
        'destination_type' => StandaloneDocker::class,
        'docker_compose_raw' => BULK_LOAD_CONTENT,
        'docker_compose' => BULK_LOAD_CONTENT,
    ]);

    return ServiceApplication::create([
        'name' => 'app',
        'image' => 'nginx:alpine',
        'description' => BULK_LOAD_CONTENT,
        'status' => 'running:healthy',
        'service_id' => $service->id,
    ]);
}

function createBulkLoadTask(Application|Service $resource, string $frequency): ScheduledTask
{
    return ScheduledTask::factory()->create([
        'team_id' => test()->team->id,
        $resource instanceof Application ? 'application_id' : 'service_id' => $resource->id,
        'frequency' => $frequency,
        'command' => BULK_LOAD_CONTENT,
        'enabled' => true,
    ]);
}

function createBulkLoadVolumeBackup(Model $resource, string $frequency): ScheduledVolumeBackup
{
    $volume = LocalPersistentVolume::create([
        'name' => 'data',
        'mount_path' => '/data',
        'host_path' => '/'.BULK_LOAD_CONTENT,
        'resource_id' => $resource->id,
        'resource_type' => $resource->getMorphClass(),
    ]);

    return $volume->scheduledBackups()->create(['team_id' => test()->team->id, 'frequency' => $frequency, 'enabled' => true]);
}

/**
 * Run the dispatcher and expect that each of its queries on the given tables names its columns and leaves out the content columns.
 *
 * @param  array<string, list<string>>  $contentColumnsByTable
 */
function expectScheduledJobManagerToSkipContent(array $contentColumnsByTable): void
{
    $queries = [];
    DB::listen(function ($query) use (&$queries) {
        $queries[] = $query->sql;
    });
    (new ScheduledJobManager)->handle();

    foreach ($contentColumnsByTable as $table => $contentColumns) {
        $tableQueries = collect($queries)->filter(fn (string $sql) => str_contains($sql, "from \"{$table}\""));
        expect($tableQueries)->not->toBeEmpty("The dispatcher did not read {$table}.");

        foreach ($tableQueries as $sql) {
            expect($sql)->not->toContain('select *');
            foreach ($contentColumns as $column) {
                expect($sql)->not->toContain("\"{$column}\"");
            }
        }
    }
}

it('does not load the content of scheduled tasks, applications, and services', function () {
    createBulkLoadTask(createBulkLoadApplication(), BULK_LOAD_NOT_DUE);
    createBulkLoadTask(createBulkLoadServiceApplication()->service, BULK_LOAD_NOT_DUE);

    expectScheduledJobManagerToSkipContent([
        'scheduled_tasks' => ['command'],
        'applications' => ['dockerfile', 'custom_labels'],
        'services' => ['docker_compose_raw', 'docker_compose'],
    ]);

    Queue::assertNothingPushed();
});

it('dispatches the due tasks of running applications and services with their full models', function () {
    $tasks = [
        createBulkLoadTask(createBulkLoadApplication(), '* * * * *'),
        createBulkLoadTask(createBulkLoadServiceApplication()->service, '* * * * *'),
    ];
    $stopped = createBulkLoadServiceApplication();
    $stopped->update(['status' => 'exited']);
    createBulkLoadTask($stopped->service, '* * * * *');

    (new ScheduledJobManager)->handle();

    Queue::assertPushed(ScheduledTaskJob::class, 2);
    foreach ($tasks as $task) {
        Queue::assertPushed(ScheduledTaskJob::class, fn (ScheduledTaskJob $job) => $job->task->is($task) && $job->task->command === BULK_LOAD_CONTENT);
    }
});

it('does not load the content of database backups, databases, and services', function () {
    $database = StandalonePostgresql::create([
        'name' => 'database',
        'image' => 'postgres:16-alpine',
        'postgres_user' => 'postgres',
        'postgres_password' => 'password',
        'postgres_db' => 'postgres',
        'postgres_conf' => BULK_LOAD_CONTENT,
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => StandaloneDocker::class,
    ]);
    $serviceDatabase = ServiceDatabase::create([
        'name' => 'postgres',
        'image' => 'postgres:16-alpine',
        'description' => BULK_LOAD_CONTENT,
        'service_id' => createBulkLoadServiceApplication()->service_id,
    ]);
    foreach ([$database, $serviceDatabase] as $backupDatabase) {
        (new ScheduledDatabaseBackup)->forceFill([
            'enabled' => true,
            'save_s3' => false,
            'frequency' => BULK_LOAD_NOT_DUE,
            'databases_to_backup' => BULK_LOAD_CONTENT,
            'database_id' => $backupDatabase->id,
            'database_type' => $backupDatabase->getMorphClass(),
            'team_id' => $this->team->id,
        ])->save();
    }

    expectScheduledJobManagerToSkipContent([
        'scheduled_database_backups' => ['databases_to_backup'],
        'standalone_postgresqls' => ['postgres_conf'],
        'service_databases' => ['description'],
        'services' => ['docker_compose_raw', 'docker_compose'],
    ]);

    Queue::assertNothingPushed();
});

it('does not load the content of volumes and their resources for volume backups and their recovery', function () {
    $application = createBulkLoadApplication();
    $applicationBackup = createBulkLoadVolumeBackup($application, BULK_LOAD_NOT_DUE);
    $serviceBackup = createBulkLoadVolumeBackup(createBulkLoadServiceApplication(), BULK_LOAD_NOT_DUE);
    $directory = LocalFileVolume::unguarded(fn () => LocalFileVolume::withoutEvents(fn () => LocalFileVolume::create([
        'uuid' => new_public_id(),
        'fs_path' => './uploads',
        'mount_path' => '/app/uploads',
        'content' => BULK_LOAD_CONTENT,
        'is_directory' => true,
        'resource_id' => $application->id,
        'resource_type' => $application->getMorphClass(),
    ])));
    $directory->scheduledBackups()->create(['team_id' => $this->team->id, 'frequency' => BULK_LOAD_NOT_DUE, 'enabled' => true]);
    $executions = collect([$applicationBackup, $serviceBackup])->map(fn (ScheduledVolumeBackup $backup) => ScheduledVolumeBackupExecution::create([
        'scheduled_volume_backup_id' => $backup->id,
        'status' => 'failed',
        'stop_recovery_pending' => true,
    ]));

    expectScheduledJobManagerToSkipContent([
        'local_persistent_volumes' => ['host_path'],
        'local_file_volumes' => ['content'],
        'applications' => ['dockerfile', 'custom_labels'],
        'service_applications' => ['description'],
        'services' => ['docker_compose_raw', 'docker_compose'],
    ]);

    Queue::assertNotPushed(VolumeBackupJob::class);
    foreach ($executions as $execution) {
        // A queued job serializes its models, so the worker loads the full rows again.
        Queue::assertPushed(VolumeBackupRecoveryJob::class, function (VolumeBackupRecoveryJob $job) use ($execution) {
            $volume = unserialize(serialize($job))->execution->scheduledVolumeBackup->backupable;

            return $job->execution->is($execution) && $volume->host_path === '/'.BULK_LOAD_CONTENT;
        });
    }
});

it('dispatches the due volume backups of applications and of the parts of a service', function () {
    $backups = [
        createBulkLoadVolumeBackup(createBulkLoadApplication(), '* * * * *'),
        createBulkLoadVolumeBackup(createBulkLoadServiceApplication(), '* * * * *'),
    ];

    (new ScheduledJobManager)->handle();

    Queue::assertPushed(VolumeBackupJob::class, 2);
    foreach ($backups as $backup) {
        Queue::assertPushed(VolumeBackupJob::class, fn (VolumeBackupJob $job) => $job->backup->is($backup));
    }
});
