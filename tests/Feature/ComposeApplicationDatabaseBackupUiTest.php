<?php

use App\Jobs\DatabaseBackupJob;
use App\Livewire\Project\Application\Backup\Index;
use App\Livewire\Project\Database\BackupEdit;
use App\Livewire\Project\Database\BackupNowButton;
use App\Livewire\Project\Database\CreateScheduledBackup;
use App\Livewire\Project\Service\BackupExecutions;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\Server;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    Queue::fake();

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->owner->teams()->attach($this->team, ['role' => 'owner']);
    $this->member = User::factory()->create();
    $this->member->teams()->attach($this->team, ['role' => 'member']);

    $this->application = composeUiApplication($this->team);
    $this->database = composeUiDatabase($this->application, 'db');
    $this->routeParameters = [
        'project_uuid' => $this->application->environment->project->uuid,
        'environment_uuid' => $this->application->environment->uuid,
        'application_uuid' => $this->application->uuid,
    ];

    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);
});

function composeUiApplication(Team $team): Application
{
    $server = Server::factory()->create(['team_id' => $team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);

    return Application::factory()->create([
        'build_pack' => 'dockercompose',
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
}

function composeUiDatabase(Application $application, string $name, array $attributes = []): ServiceDatabase
{
    $database = ServiceDatabase::create([
        'application_id' => $application->id,
        'name' => $name,
        'image' => 'postgres:16',
        'status' => 'running:healthy',
    ]);
    $database->forceFill($attributes)->save();

    return $database;
}

function composeUiSchedule(ServiceDatabase $database, Team $team): ScheduledDatabaseBackup
{
    return ScheduledDatabaseBackup::create([
        'team_id' => $team->id,
        'frequency' => 'daily',
        'enabled' => true,
        'database_type' => $database->getMorphClass(),
        'database_id' => $database->id,
    ])->fresh();
}

it('creates a backup schedule for a database of a Compose application in the team of the application', function () {
    Livewire::test(CreateScheduledBackup::class, ['application' => $this->application])
        ->set('selectedDatabaseUuid', $this->database->uuid)
        ->set('frequency', 'daily')
        ->call('submit')
        ->assertRedirectToRoute('project.application.backup.index', [
            ...$this->routeParameters,
            'backup_uuid' => ScheduledDatabaseBackup::query()->sole()->uuid,
        ]);

    $backup = ScheduledDatabaseBackup::query()->sole();
    expect($backup->database_id)->toBe($this->database->id)
        ->and($backup->database_type)->toBe($this->database->getMorphClass())
        ->and($backup->team_id)->toBe($this->team->id)
        ->and($backup->enabled)->toBeTrue();
});

it('does not create a backup schedule for a database that was removed from the Compose file', function () {
    $removed = composeUiDatabase($this->application, 'old-db', ['is_removed_from_compose' => true]);

    Livewire::test(CreateScheduledBackup::class, ['application' => $this->application])
        ->set('selectedDatabaseUuid', $removed->uuid)
        ->set('frequency', 'daily')
        ->call('submit')
        ->assertHasErrors('selectedDatabaseUuid');

    expect(ScheduledDatabaseBackup::query()->count())->toBe(0);
});

it('does not create a backup schedule for a database of another application', function () {
    $otherDatabase = composeUiDatabase(composeUiApplication($this->team), 'db');

    Livewire::test(CreateScheduledBackup::class, ['application' => $this->application])
        ->set('selectedDatabaseUuid', $otherDatabase->uuid)
        ->set('frequency', 'daily')
        ->call('submit')
        ->assertHasErrors('selectedDatabaseUuid');

    expect(ScheduledDatabaseBackup::query()->count())->toBe(0);
});

it('read-only member cannot create a backup schedule for a Compose application database', function () {
    $this->actingAs($this->member);

    Livewire::test(CreateScheduledBackup::class, ['application' => $this->application])
        ->set('selectedDatabaseUuid', $this->database->uuid)
        ->set('frequency', 'daily')
        ->call('submit')
        ->assertDispatched('error');

    expect(ScheduledDatabaseBackup::query()->count())->toBe(0);
});

it('opens a database backup schedule of the application from the backups page link', function () {
    $backup = composeUiSchedule($this->database, $this->team);

    $this->get(route('project.application.backup.index', [...$this->routeParameters, 'backup_uuid' => $backup->uuid]))
        ->assertOk();
});

it('does not open a backup schedule of a database of another application', function () {
    $otherBackup = composeUiSchedule(composeUiDatabase(composeUiApplication($this->team), 'db'), $this->team);

    $this->get(route('project.application.backup.index', [...$this->routeParameters, 'backup_uuid' => $otherBackup->uuid]))
        ->assertNotFound();

    Livewire::test(Index::class, ['application' => $this->application])
        ->call('openSchedule', $otherBackup->uuid)
        ->assertNotFound();
});

it('read-only member cannot open a database backup schedule', function () {
    $backup = composeUiSchedule($this->database, $this->team);
    $this->actingAs($this->member);

    Livewire::test(Index::class, ['application' => $this->application])
        ->call('openSchedule', $backup->uuid)
        ->assertForbidden();
});

it('user of another team cannot open the backups page of the application', function () {
    $outsider = User::factory()->create();
    $otherTeam = Team::factory()->create();
    $outsider->teams()->attach($otherTeam, ['role' => 'owner']);
    $this->actingAs($outsider);
    session(['currentTeam' => $otherTeam]);

    $this->get(route('project.application.backup.index', $this->routeParameters))->assertNotFound();

    Livewire::test(Index::class, ['application' => $this->application])->assertForbidden();
});

it('queues a backup of a Compose application database and returns to the application backups page', function () {
    $backup = composeUiSchedule($this->database, $this->team);

    Livewire::test(BackupNowButton::class, ['backup' => $backup])
        ->call('backupNow')
        ->assertRedirectToRoute('project.application.backup.index', $this->routeParameters);

    Queue::assertPushed(DatabaseBackupJob::class, fn (DatabaseBackupJob $job): bool => $job->backup->is($backup));
});

it('deletes a backup schedule of a Compose application database and returns to the application backups page', function () {
    InstanceSettings::get()->update(['disable_two_step_confirmation' => true]);
    $backup = composeUiSchedule($this->database, $this->team);

    Livewire::test(BackupEdit::class, ['backup' => $backup, 'availableS3Storages' => collect(), 'section' => 'danger'])
        ->call('delete', '')
        ->assertRedirectToRoute('project.application.backup.index', $this->routeParameters);

    expect(ScheduledDatabaseBackup::find($backup->id))->toBeNull();
});

it('lists the backup runs of the application databases and not those of other applications', function () {
    $execution = ScheduledDatabaseBackupExecution::create([
        'scheduled_database_backup_id' => composeUiSchedule($this->database, $this->team)->id,
        'status' => 'success',
        'database_name' => 'app',
    ]);
    $otherExecution = ScheduledDatabaseBackupExecution::create([
        'scheduled_database_backup_id' => composeUiSchedule(composeUiDatabase(composeUiApplication($this->team), 'db'), $this->team)->id,
        'status' => 'success',
        'database_name' => 'app',
    ]);

    Livewire::test(BackupExecutions::class, ['application' => $this->application])
        ->assertViewHas('executions', fn ($executions): bool => collect($executions->items())->pluck('uuid')->all() === [$execution->uuid])
        ->call('openExecution', $execution->uuid)
        ->assertSet('selectedExecution.uuid', $execution->uuid)
        ->call('openExecution', $otherExecution->uuid)
        ->assertNotFound();
});
