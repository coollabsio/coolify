<?php

use App\Livewire\Project\Database\BackupEdit;
use App\Livewire\Project\Shared\Storages\VolumeBackups;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledVolumeBackup;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

/**
 * The backup forms store a preselected S3 storage also while S3 backups are off. A member without write on the
 * whole team must not turn S3 on for that stored storage, because the backup then sends its credentials to the
 * server of the resource.
 */
beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0, 'is_api_enabled' => true]));

    $this->team = Team::factory()->create();
    $this->admin = User::factory()->create();
    $this->team->members()->attach($this->admin, ['role' => 'admin']);

    $privateKey = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $server = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => $privateKey->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $this->team->id])->id]);
    $this->application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $this->volume = LocalPersistentVolume::create([
        'name' => 'app-data',
        'mount_path' => '/data',
        'resource_id' => $this->application->id,
        'resource_type' => $this->application->getMorphClass(),
    ]);
    $this->database = StandalonePostgresql::create([
        'name' => 'pg',
        'image' => 'postgres:16-alpine',
        'postgres_user' => 'postgres',
        'postgres_password' => 'password',
        'postgres_db' => 'postgres',
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $this->s3Storage = S3Storage::create([
        'name' => 'Team S3',
        'region' => 'us-east-1',
        'key' => 'key',
        'secret' => 'secret',
        'bucket' => 'team-bucket',
        'endpoint' => 'https://s3.example.com',
        'is_usable' => true,
        'team_id' => $this->team->id,
    ]);

    $this->member = User::factory()->create();
    $this->team->members()->attach($this->member, ['role' => 'member', 'access' => json_encode([
        ['scope' => 'resource', 'uuid' => $this->application->uuid, 'levels' => ['read', 'write']],
        ['scope' => 'resource', 'uuid' => $this->database->uuid, 'levels' => ['read', 'write']],
    ])]);
});

function scopedMemberS3ActAs(User $user): void
{
    test()->actingAs($user);
    session(['currentTeam' => test()->team]);
}

function scopedMemberS3Token(): string
{
    $token = test()->member->createToken('scoped', ['read', 'write'], null, test()->team->id);
    $token->accessToken->forceFill(['scopes' => [
        ['scope' => 'resource', 'uuid' => test()->application->uuid],
        ['scope' => 'resource', 'uuid' => test()->database->uuid],
    ]])->save();

    return $token->plainTextToken;
}

/** An admin saves the volume backup form with S3 off, which stores the preselected storage. */
function scopedMemberS3AdminSavesVolumeBackupWithS3Off(): ScheduledVolumeBackup
{
    scopedMemberS3ActAs(test()->admin);
    Livewire::test(VolumeBackups::class, ['storage' => test()->volume, 'resource' => test()->application])
        ->set('frequency', 'daily')
        ->call('save');

    $backup = ScheduledVolumeBackup::query()->sole();
    expect($backup->save_s3)->toBeFalse()
        ->and($backup->s3Storages()->pluck('s3_storages.id')->all())->toBe([test()->s3Storage->id]);

    return $backup;
}

function scopedMemberS3DatabaseBackupWithS3Off(): ScheduledDatabaseBackup
{
    $backup = ScheduledDatabaseBackup::create([
        'frequency' => '0 0 * * *',
        'save_s3' => false,
        's3_storage_id' => test()->s3Storage->id,
        'database_type' => test()->database->getMorphClass(),
        'database_id' => test()->database->id,
        'team_id' => test()->team->id,
    ]);
    $backup->syncS3Storages([test()->s3Storage->id]);

    return $backup;
}

test('member with write on one application cannot enable S3 on a volume backup with a stored storage', function () {
    $backup = scopedMemberS3AdminSavesVolumeBackupWithS3Off();

    scopedMemberS3ActAs($this->member);
    Livewire::test(VolumeBackups::class, ['storage' => $this->volume, 'resource' => $this->application])
        ->call('toggleS3');

    expect($backup->fresh()->save_s3)->toBeFalse();
});

test('member with write on one application can still change a volume backup without S3', function () {
    $backup = scopedMemberS3AdminSavesVolumeBackupWithS3Off();

    scopedMemberS3ActAs($this->member);
    Livewire::test(VolumeBackups::class, ['storage' => $this->volume, 'resource' => $this->application])
        ->set('retentionAmountLocally', 9)
        ->call('save');

    expect($backup->fresh())
        ->save_s3->toBeFalse()
        ->retention_amount_locally->toBe(9);
});

test('admin can enable S3 on a volume backup with a stored storage', function () {
    $backup = scopedMemberS3AdminSavesVolumeBackupWithS3Off();

    Livewire::test(VolumeBackups::class, ['storage' => $this->volume, 'resource' => $this->application])
        ->call('toggleS3');

    expect($backup->fresh()->save_s3)->toBeTrue();
});

test('member with write on one database cannot enable S3 on its backup with a stored storage', function () {
    $backup = scopedMemberS3DatabaseBackupWithS3Off();

    scopedMemberS3ActAs($this->member);
    Livewire::test(BackupEdit::class, ['backup' => $backup->fresh(), 'availableS3Storages' => $this->team->s3s])
        ->call('toggleS3');

    expect($backup->fresh()->save_s3)->toBeFalse();
});

test('scoped member token cannot enable S3 on a volume backup with a stored storage', function () {
    $backup = scopedMemberS3AdminSavesVolumeBackupWithS3Off();
    auth()->forgetGuards();
    $token = scopedMemberS3Token();

    $this->withToken($token)
        ->putJson("/api/v1/applications/{$this->application->uuid}/storages/{$this->volume->uuid}/backups", [
            'frequency' => 'daily',
            'save_s3' => true,
            's3_storage_uuid' => $this->s3Storage->uuid,
        ])
        ->assertForbidden();

    expect($backup->fresh()->save_s3)->toBeFalse();
});

test('scoped member token cannot enable S3 on a database backup with a stored storage', function () {
    $backup = scopedMemberS3DatabaseBackupWithS3Off();
    $token = scopedMemberS3Token();

    $this->withToken($token)
        ->patchJson("/api/v1/databases/{$this->database->uuid}/backups/{$backup->uuid}", [
            'save_s3' => true,
            's3_storage_uuid' => $this->s3Storage->uuid,
        ])
        ->assertForbidden();

    expect($backup->fresh()->save_s3)->toBeFalse();
});
