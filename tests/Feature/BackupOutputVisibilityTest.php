<?php

use App\Livewire\Project\Database\Backup\ExecutionHistory;
use App\Livewire\Project\Database\BackupExecutions as ScheduleExecutions;
use App\Livewire\Project\Service\BackupExecutions as ServiceExecutions;
use App\Livewire\Project\Shared\Storages\VolumeBackups;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Features\SupportTesting\Testable;
use Livewire\Livewire;

uses(RefreshDatabase::class);

// Backup output is command output: like the API, the UI shows it only to users who can read the secrets of the resource.

beforeEach(function () {
    Server::flushIdentityMap();
    config()->set('app.maintenance.store', 'array');
    InstanceSettings::forceCreate(['id' => 0]);

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->member = User::factory()->create();
    $this->team->members()->attach($this->owner->id, ['role' => 'owner']);
    $this->team->members()->attach($this->member->id, ['role' => 'member']);
    session(['currentTeam' => $this->team]);

    $server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $this->destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $this->environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $this->team->id])->id]);
    $this->s3 = S3Storage::create([
        'name' => 'offsite',
        'region' => 'us-east-1',
        'key' => 'key',
        'secret' => 'secret',
        'bucket' => 'backups',
        'endpoint' => 'https://1.1.1.1',
        'team_id' => $this->team->id,
    ]);

    $this->output = 'dump failed: rejected key 7f3a9c1e5b';
    $this->replicaOutput = 'upload failed: denied for 7f3a9c1e5b';
});

function backupOutputDatabaseExecution($test, Model $database): ScheduledDatabaseBackupExecution
{
    $backup = ScheduledDatabaseBackup::create([
        'team_id' => $test->team->id,
        'frequency' => '0 0 * * *',
        'save_s3' => false,
        'database_id' => $database->id,
        'database_type' => $database->getMorphClass(),
    ]);
    $execution = ScheduledDatabaseBackupExecution::create([
        'scheduled_database_backup_id' => $backup->id,
        'status' => 'failed',
        'database_name' => 'postgres',
        'message' => $test->output,
    ]);
    $execution->s3Replicas()->create(['s3_storage_id' => $test->s3->id, 's3_uploaded' => false, 'message' => $test->replicaOutput]);

    return $execution;
}

function backupOutputVolumeExecution($test, Model $resource): ScheduledVolumeBackupExecution
{
    $volume = LocalPersistentVolume::create([
        'name' => 'data-'.$resource->id,
        'mount_path' => '/data',
        'resource_id' => $resource->id,
        'resource_type' => $resource->getMorphClass(),
    ]);
    $backup = $volume->scheduledBackups()->create(['team_id' => $test->team->id, 'frequency' => 'daily']);
    $execution = ScheduledVolumeBackupExecution::create([
        'scheduled_volume_backup_id' => $backup->id,
        'status' => 'failed',
        'message' => $test->output,
    ]);
    $execution->s3Replicas()->create(['s3_storage_id' => $test->s3->id, 's3_uploaded' => false, 'message' => $test->replicaOutput]);

    return $execution;
}

/**
 * What the browser receives: the rendered HTML and the component state.
 */
function backupOutputSeenIn(Testable $component): string
{
    return html_entity_decode($component->html(), ENT_QUOTES).json_encode($component->snapshot);
}

/**
 * Mount one of the components that show backup output, as the signed-in user.
 */
function backupOutputComponent($test, string $kind): Testable
{
    if ($kind === 'database execution history') {
        $database = create_standalone_postgresql($test->environment->id, $test->destination);
        $execution = backupOutputDatabaseExecution($test, $database);

        return Livewire::test(ExecutionHistory::class, ['database' => $database])->call('openExecution', $execution->uuid);
    }
    if ($kind === 'executions of a volume schedule') {
        $application = Application::factory()->create([
            'environment_id' => $test->environment->id,
            'destination_id' => $test->destination->id,
            'destination_type' => $test->destination->getMorphClass(),
        ]);
        $execution = backupOutputVolumeExecution($test, $application);

        return Livewire::test(VolumeBackups::class, [
            'storage' => $execution->scheduledVolumeBackup->backupable,
            'resource' => $application,
            'section' => 'executions',
        ]);
    }

    $service = Service::factory()->create([
        'server_id' => $test->destination->server_id,
        'destination_id' => $test->destination->id,
        'destination_type' => $test->destination->getMorphClass(),
        'environment_id' => $test->environment->id,
    ]);
    $serviceDatabase = ServiceDatabase::create([
        'service_id' => $service->id,
        'name' => 'db',
        'image' => 'postgres:16-alpine',
        'custom_type' => 'postgresql',
    ]);
    $execution = $kind === 'service execution history, volume backup'
        ? backupOutputVolumeExecution($test, $serviceDatabase)
        : backupOutputDatabaseExecution($test, $serviceDatabase);

    return $kind === 'executions of a service database schedule'
        ? Livewire::test(ScheduleExecutions::class, ['backup' => $execution->scheduledDatabaseBackup])
        : Livewire::test(ServiceExecutions::class, ['service' => $service])->call('openExecution', $execution->uuid);
}

dataset('components with an execution list', [
    'executions of a service database schedule',
    'executions of a volume schedule',
]);

dataset('components that show backup output', [
    'database execution history',
    'service execution history, database backup',
    'service execution history, volume backup',
    'executions of a service database schedule',
    'executions of a volume schedule',
]);

it('hides backup output from a member who cannot read the secrets of the resource', function (string $kind) {
    $this->actingAs($this->member);

    expect(backupOutputSeenIn(backupOutputComponent($this, $kind)))
        ->not->toContain('dump failed')
        ->not->toContain('upload failed');
})->with('components that show backup output');

it('shows backup output to a user who can read the secrets of the resource', function (string $kind) {
    $this->actingAs($this->owner);

    expect(backupOutputSeenIn(backupOutputComponent($this, $kind)))->toContain($this->output);
})->with('components that show backup output');

it('shows the S3 upload errors of an execution list to a user who can read the secrets of the resource', function (string $kind) {
    $this->actingAs($this->owner);

    expect(backupOutputSeenIn(backupOutputComponent($this, $kind)))->toContain($this->replicaOutput);
})->with('components with an execution list');

it('does not show the output of an execution of another schedule through a schedule execution list', function () {
    $this->actingAs($this->owner);
    $ownDatabase = create_standalone_postgresql($this->environment->id, $this->destination);
    $ownExecution = backupOutputDatabaseExecution($this, $ownDatabase);

    $otherTeam = Team::factory()->create();
    $otherServer = Server::factory()->create([
        'team_id' => $otherTeam->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $otherTeam->id])->id,
    ]);
    $otherDatabase = create_standalone_postgresql(
        Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $otherTeam->id])->id])->id,
        StandaloneDocker::where('server_id', $otherServer->id)->firstOrFail(),
    );
    $otherBackup = ScheduledDatabaseBackup::create([
        'team_id' => $otherTeam->id,
        'frequency' => '0 0 * * *',
        'save_s3' => false,
        'database_id' => $otherDatabase->id,
        'database_type' => $otherDatabase->getMorphClass(),
    ]);
    $otherExecution = ScheduledDatabaseBackupExecution::create([
        'scheduled_database_backup_id' => $otherBackup->id,
        'status' => 'failed',
        'database_name' => 'postgres',
        'message' => 'other team output',
    ]);

    $component = Livewire::test(ScheduleExecutions::class, ['backup' => $ownExecution->scheduledDatabaseBackup]);

    expect($component->call('executionMessage', $otherExecution->id)->effects['returns'] ?? [])->toBe([null])
        ->and($component->call('executionMessage', $ownExecution->id)->effects['returns'] ?? [])->toBe([$this->output]);
});
