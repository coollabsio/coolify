<?php

use App\Jobs\DatabaseBackupJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\EnvironmentConfigLink;
use App\Models\InstanceSettings;
use App\Models\LocalPersistentVolume;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledVolumeBackup;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use App\Services\ProjectConfig\ManagedResources;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('app.maintenance.store', 'array');
    config()->set('cache.default', 'array');
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);
    $this->token = $this->user->createToken('parity-backup-token', ['*'], null, $this->team->id);
    $this->headers = [
        'Authorization' => 'Bearer '.$this->token->plainTextToken,
        'Content-Type' => 'application/json',
    ];

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
});

function parityBackupDatabase(object $context, array $overrides = []): StandalonePostgresql
{
    return StandalonePostgresql::create([
        'name' => 'parity-backup-db',
        'image' => 'postgres:16-alpine',
        'postgres_user' => 'postgres',
        'postgres_password' => 'password',
        'postgres_db' => 'postgres',
        'status' => 'running',
        'environment_id' => $context->environment->id,
        'destination_id' => $context->destination->id,
        'destination_type' => $context->destination->getMorphClass(),
        ...$overrides,
    ]);
}

function parityBackupApplication(object $context): Application
{
    return Application::factory()->create([
        'environment_id' => $context->environment->id,
        'destination_id' => $context->destination->id,
        'destination_type' => $context->destination->getMorphClass(),
    ]);
}

function parityBackupVolume(Application $application): LocalPersistentVolume
{
    return LocalPersistentVolume::create([
        'name' => 'parity-backup-volume',
        'mount_path' => '/data',
        'resource_id' => $application->id,
        'resource_type' => $application->getMorphClass(),
    ]);
}

function parityBackupS3(Team $team, string $name, bool $usable = true): S3Storage
{
    return S3Storage::create([
        'name' => $name,
        'region' => 'us-east-1',
        'key' => 'key',
        'secret' => 'secret',
        'bucket' => str($name)->slug()->toString(),
        'endpoint' => 'https://s3.example.com',
        'team_id' => $team->id,
        'is_usable' => $usable,
    ]);
}

it('refuses backup_now when creating a schedule for a stopped database', function () {
    Queue::fake();
    $database = parityBackupDatabase($this, ['status' => 'exited:unhealthy']);

    $this->withHeaders($this->headers)
        ->postJson("/api/v1/databases/{$database->uuid}/backups", [
            'frequency' => 'daily',
            'backup_now' => true,
        ])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('backup_now');

    expect(ScheduledDatabaseBackup::query()->count())->toBe(0);
    Queue::assertNotPushed(DatabaseBackupJob::class);
});

it('creates and updates a backup schedule of a stopped database without backup_now', function () {
    Queue::fake();
    $database = parityBackupDatabase($this, ['status' => 'exited:unhealthy']);

    $response = $this->withHeaders($this->headers)
        ->postJson("/api/v1/databases/{$database->uuid}/backups", ['frequency' => 'daily'])
        ->assertCreated();

    $backup = ScheduledDatabaseBackup::where('uuid', $response->json('uuid'))->sole();
    $this->withHeaders($this->headers)
        ->patchJson("/api/v1/databases/{$database->uuid}/backups/{$backup->uuid}", ['frequency' => 'hourly'])
        ->assertOk();

    expect($backup->fresh()->frequency)->toBe('hourly');
    Queue::assertNotPushed(DatabaseBackupJob::class);
});

it('refuses backup_now when updating a schedule of a stopped database and keeps its values', function () {
    Queue::fake();
    $database = parityBackupDatabase($this, ['status' => 'exited:unhealthy']);
    $backup = ScheduledDatabaseBackup::create([
        'team_id' => $this->team->id,
        'frequency' => 'daily',
        'database_id' => $database->id,
        'database_type' => $database->getMorphClass(),
    ]);

    $this->withHeaders($this->headers)
        ->patchJson("/api/v1/databases/{$database->uuid}/backups/{$backup->uuid}", [
            'frequency' => 'hourly',
            'backup_now' => true,
        ])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('backup_now');

    expect($backup->fresh()->frequency)->toBe('daily');
    Queue::assertNotPushed(DatabaseBackupJob::class);
});

it('only accepts a usable S3 storage when creating a database backup schedule', function () {
    $database = parityBackupDatabase($this);
    $unusable = parityBackupS3($this->team, 'Unusable S3', false);

    $this->withHeaders($this->headers)
        ->postJson("/api/v1/databases/{$database->uuid}/backups", [
            'frequency' => 'daily',
            'save_s3' => true,
            's3_storage_uuid' => $unusable->uuid,
        ])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('s3_storage_uuid');

    expect(ScheduledDatabaseBackup::query()->count())->toBe(0);
});

it('keeps the selected S3 destination of a database backup when it is unusable', function () {
    $database = parityBackupDatabase($this);
    $storage = parityBackupS3($this->team, 'Current S3');
    $backup = ScheduledDatabaseBackup::create([
        'team_id' => $this->team->id,
        'frequency' => 'daily',
        'save_s3' => true,
        's3_storage_id' => $storage->id,
        'database_id' => $database->id,
        'database_type' => $database->getMorphClass(),
    ]);
    $backup->syncS3Storages([$storage->id]);
    $storage->update(['is_usable' => false]);

    $this->withHeaders($this->headers)
        ->patchJson("/api/v1/databases/{$database->uuid}/backups/{$backup->uuid}", [
            'frequency' => 'hourly',
            'save_s3' => true,
            's3_storage_uuid' => $storage->uuid,
        ])
        ->assertOk();

    expect($backup->fresh()->frequency)->toBe('hourly')
        ->and($backup->selectedS3Storages()->pluck('id')->all())->toBe([$storage->id]);
});

it('rejects adding a new unusable S3 destination to a database backup', function () {
    $database = parityBackupDatabase($this);
    $current = parityBackupS3($this->team, 'Current S3');
    $unusable = parityBackupS3($this->team, 'New Unusable S3', false);
    $backup = ScheduledDatabaseBackup::create([
        'team_id' => $this->team->id,
        'frequency' => 'daily',
        'save_s3' => true,
        's3_storage_id' => $current->id,
        'database_id' => $database->id,
        'database_type' => $database->getMorphClass(),
    ]);
    $backup->syncS3Storages([$current->id]);

    $this->withHeaders($this->headers)
        ->patchJson("/api/v1/databases/{$database->uuid}/backups/{$backup->uuid}", [
            'save_s3' => true,
            's3_storage_uuids' => [$current->uuid, $unusable->uuid],
        ])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('s3_storage_uuids');

    expect($backup->selectedS3Storages()->pluck('id')->all())->toBe([$current->id]);
});

it('keeps the selected S3 destination of a volume backup when it is unusable', function () {
    $application = parityBackupApplication($this);
    $volume = parityBackupVolume($application);
    $storage = parityBackupS3($this->team, 'Current S3');

    $this->withHeaders($this->headers)
        ->putJson("/api/v1/applications/{$application->uuid}/storages/{$volume->uuid}/backups", [
            'frequency' => 'daily',
            'save_s3' => true,
            's3_storage_uuid' => $storage->uuid,
        ])
        ->assertCreated();

    $storage->update(['is_usable' => false]);

    $this->withHeaders($this->headers)
        ->putJson("/api/v1/applications/{$application->uuid}/storages/{$volume->uuid}/backups", [
            'frequency' => 'hourly',
            'save_s3' => true,
            's3_storage_uuid' => $storage->uuid,
        ])
        ->assertOk();

    $backup = ScheduledVolumeBackup::query()->sole();
    expect($backup->frequency)->toBe('hourly')
        ->and($backup->selectedS3Storages()->pluck('id')->all())->toBe([$storage->id]);
});

it('rejects switching a volume backup to an unusable S3 destination', function () {
    $application = parityBackupApplication($this);
    $volume = parityBackupVolume($application);
    $current = parityBackupS3($this->team, 'Current S3');
    $unusable = parityBackupS3($this->team, 'New Unusable S3', false);

    $this->withHeaders($this->headers)
        ->putJson("/api/v1/applications/{$application->uuid}/storages/{$volume->uuid}/backups", [
            'frequency' => 'daily',
            'save_s3' => true,
            's3_storage_uuid' => $current->uuid,
        ])
        ->assertCreated();

    $this->withHeaders($this->headers)
        ->putJson("/api/v1/applications/{$application->uuid}/storages/{$volume->uuid}/backups", [
            'frequency' => 'daily',
            'save_s3' => true,
            's3_storage_uuid' => $unusable->uuid,
        ])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('s3_storage_uuid');

    $backup = ScheduledVolumeBackup::query()->sole();
    expect($backup->selectedS3Storages()->pluck('id')->all())->toBe([$current->id]);
});

it('updates a backup schedule of a managed database through the API', function () {
    EnvironmentConfigLink::factory()->create([
        'environment_id' => $this->environment->id,
        'mode' => 'git',
        'branch' => 'main',
        'file_path' => 'coolify.json',
    ]);
    $database = ManagedResources::whileApplying(fn () => StandalonePostgresql::forceCreate([
        'name' => 'parity-managed-db',
        'config_key' => 'db',
        'image' => 'postgres:16-alpine',
        'postgres_user' => 'postgres',
        'postgres_password' => 'password',
        'postgres_db' => 'postgres',
        'status' => 'running',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
    ]));
    $backup = ScheduledDatabaseBackup::create([
        'team_id' => $this->team->id,
        'frequency' => 'daily',
        'database_id' => $database->id,
        'database_type' => $database->getMorphClass(),
    ]);

    $this->withHeaders($this->headers)
        ->patchJson("/api/v1/databases/{$database->uuid}/backups/{$backup->uuid}", ['frequency' => 'hourly'])
        ->assertOk();

    expect($backup->fresh()->frequency)->toBe('hourly');
});

it('refuses a backup schedule update for a read-only team member', function () {
    $database = parityBackupDatabase($this);
    $backup = ScheduledDatabaseBackup::create([
        'team_id' => $this->team->id,
        'frequency' => 'daily',
        'database_id' => $database->id,
        'database_type' => $database->getMorphClass(),
    ]);
    $member = User::factory()->create();
    $this->team->members()->attach($member->id, ['role' => 'member']);
    $memberToken = $member->createToken('parity-member-token', ['write'], null, $this->team->id)->plainTextToken;
    auth()->forgetGuards();

    $this->withHeaders([
        'Authorization' => 'Bearer '.$memberToken,
        'Content-Type' => 'application/json',
    ])
        ->patchJson("/api/v1/databases/{$database->uuid}/backups/{$backup->uuid}", ['frequency' => 'hourly'])
        ->assertForbidden();

    expect($backup->fresh()->frequency)->toBe('daily');
});
