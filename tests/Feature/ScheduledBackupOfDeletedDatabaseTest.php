<?php

use App\Jobs\DeleteResourceJob;
use App\Jobs\ScheduledJobManager;
use App\Models\DatabaseBackupS3Replica;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Storage;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0]));
    Queue::fake();
    Notification::fake();
    Process::fake();
    Carbon::setTestNow(Carbon::create(2026, 5, 27, 12, 0, 0, 'UTC'));

    $this->team = Team::factory()->create();
    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $this->server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $this->environment = Environment::factory()->create([
        'project_id' => Project::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $this->s3 = S3Storage::create([
        'name' => 'backups', 'region' => 'us-east-1', 'key' => 'key', 'secret' => 'secret',
        'bucket' => 'backups', 'endpoint' => 'https://1.1.1.1', 'team_id' => $this->team->id, 'is_usable' => true,
    ]);
    Storage::partialMock()->shouldReceive('build')->andReturnUsing(fn () => $this->bucket);
    Storage::fake('ssh-keys');
    Storage::fake('ssh-mux');
    $this->bucket = Storage::fake('database-backups-s3');
});

it('deletes the backup files of a deleted database when the scheduler runs before DeleteResourceJob', function () {
    $database = StandalonePostgresql::create([
        'name' => 'pg', 'image' => 'postgres:16-alpine', 'postgres_user' => 'postgres', 'postgres_password' => 'password',
        'postgres_db' => 'postgres', 'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id, 'destination_type' => $this->destination->getMorphClass(),
    ]);
    $backup = ScheduledDatabaseBackup::create([
        'team_id' => $this->team->id, 'frequency' => '0 3 * * *', 'save_s3' => true, 's3_storage_id' => $this->s3->id,
        'database_id' => $database->id, 'database_type' => $database->getMorphClass(),
    ]);
    $filename = '/data/coolify/backups/databases/team/pg/pg-dump-postgres-1.dmp';
    $execution = ScheduledDatabaseBackupExecution::create([
        'scheduled_database_backup_id' => $backup->id, 'status' => 'success', 'database_name' => 'postgres',
        'filename' => $filename, 's3_uploaded' => true,
    ]);
    DatabaseBackupS3Replica::create(['execution_id' => $execution->id, 's3_storage_id' => $this->s3->id, 's3_uploaded' => true]);
    $this->bucket->put($filename, 'dump');

    // The page and the API soft delete first, then queue DeleteResourceJob. The scheduler runs every minute.
    $database->delete();
    (new ScheduledJobManager('backups'))->handle();
    (new DeleteResourceJob($database, deleteBackups: true))->handle();

    Process::assertRan(fn ($process): bool => str_contains(remoteProcessScript($process), "rm -f '{$filename}'"));
    expect($this->bucket->exists($filename))->toBeFalse();
});

it('keeps the backup schedule of a database in a service that is being deleted', function () {
    $service = Service::factory()->create([
        'environment_id' => $this->environment->id,
        'server_id' => $this->server->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
    ]);
    $database = ServiceDatabase::create(['name' => 'postgres', 'service_id' => $service->id, 'image' => 'postgres:16-alpine']);
    $backup = ScheduledDatabaseBackup::create([
        'team_id' => $this->team->id, 'frequency' => '0 3 * * *',
        'database_id' => $database->id, 'database_type' => $database->getMorphClass(),
    ]);

    $service->delete();
    (new ScheduledJobManager('backups'))->handle();

    expect(ScheduledDatabaseBackup::find($backup->id))->not->toBeNull();
});

it('deletes the backup schedule of a database that no longer exists', function () {
    $database = StandalonePostgresql::create([
        'name' => 'pg', 'image' => 'postgres:16-alpine', 'postgres_user' => 'postgres', 'postgres_password' => 'password',
        'postgres_db' => 'postgres', 'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id, 'destination_type' => $this->destination->getMorphClass(),
    ]);
    $backup = ScheduledDatabaseBackup::create([
        'team_id' => $this->team->id, 'frequency' => '0 3 * * *',
        'database_id' => $database->id, 'database_type' => $database->getMorphClass(),
    ]);
    DB::table($database->getTable())->where('id', $database->id)->delete();

    (new ScheduledJobManager('backups'))->handle();

    expect(ScheduledDatabaseBackup::find($backup->id))->toBeNull();
});
