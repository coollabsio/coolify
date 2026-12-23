<?php

use App\Http\Middleware\HandleInertiaRequests;
use App\Jobs\DatabaseBackupJob;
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
use Inertia\Testing\AssertableInertia;

/*
 * The Svelte backups page of a Docker Compose application with database containers, and the database backup
 * endpoints (Web\Database\DatabaseBackupsController) for a database of such an application.
 */

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    config()->set('app.maintenance.store', 'array');
    config()->set('ui.stack', 'svelte');
    Queue::fake();

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->owner->teams()->attach($this->team, ['role' => 'owner']);
    $this->member = User::factory()->create();
    $this->member->teams()->attach($this->team, ['role' => 'member']);

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $this->application = Application::factory()->create([
        'build_pack' => 'dockercompose',
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $this->database = ServiceDatabase::create([
        'application_id' => $this->application->id,
        'name' => 'db',
        'image' => 'postgres:16',
        'status' => 'running:healthy',
    ]);
    $this->pagePath = "/project/{$project->uuid}/environment/{$environment->uuid}/application/{$this->application->uuid}/backups";

    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);
});

function svelteComposeSchedule(ServiceDatabase $database, Team $team, array $attributes = []): ScheduledDatabaseBackup
{
    return ScheduledDatabaseBackup::create([
        'team_id' => $team->id,
        'frequency' => 'daily',
        'enabled' => true,
        'database_type' => $database->getMorphClass(),
        'database_id' => $database->id,
        ...$attributes,
    ])->fresh();
}

it('lists the database backup schedules of a Compose application and offers its databases', function () {
    $backup = svelteComposeSchedule($this->database, $this->team, ['enabled' => false]);
    ScheduledDatabaseBackupExecution::create(['scheduled_database_backup_id' => $backup->id, 'status' => 'failed', 'database_name' => 'db']);
    ServiceDatabase::create(['application_id' => $this->application->id, 'name' => 'gone', 'image' => 'postgres:16'])
        ->forceFill(['is_removed_from_compose' => true])->save();

    $this->get($this->pagePath)->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->component('Resource/ApplicationBackups')
        ->where('isCompose', true)
        ->has('backups', 1)
        ->where('backups.0.uuid', $backup->uuid)
        ->where('backups.0.kind', 'database')
        ->where('backups.0.removedFromCompose', false)
        // A disabled schedule shows Disabled, not the failure of its last run.
        ->where('backups.0.statusLabel', 'Disabled')
        ->where('backups.0.executions', 1)
        ->has('databaseCreate.options', 1)
        ->where('databaseCreate.options.0.value', $this->database->uuid)
        ->where('executions.total', 1)
        ->where('executions.executions.0.target', 'db')
        ->where('backup', null));
});

it('opens the dialog of a database schedule of the application from backup_uuid', function () {
    $backup = svelteComposeSchedule($this->database, $this->team);

    $this->get($this->pagePath.'?backup_uuid='.$backup->uuid)->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->where('backup.uuid', $backup->uuid)
        ->where('backup.databaseName', 'db'));

    $this->get($this->pagePath.'?backup_uuid=unknown')->assertNotFound();
});

it('creates a database backup schedule for the application and opens it on the backups page of the application', function () {
    $response = $this->postJson("/resources/backups/database/{$this->database->uuid}/schedules", ['frequency' => 'daily'])->assertOk();

    $backup = ScheduledDatabaseBackup::query()->where('database_id', $this->database->id)->firstOrFail();
    expect($backup->database_type)->toBe($this->database->getMorphClass())
        ->and($backup->team_id)->toBe($this->team->id)
        ->and($response->json('redirect'))->toBe($this->pagePath.'?backup_uuid='.$backup->uuid);
});

it('refuses a schedule for a database that is no longer in the Compose file', function () {
    $this->database->forceFill(['is_removed_from_compose' => true])->save();

    $this->postJson("/resources/backups/database/{$this->database->uuid}/schedules", ['frequency' => 'daily'])
        ->assertUnprocessable()
        ->assertJsonPath('errors.selectedDatabaseUuid.0', 'Select a database of this resource that supports scheduled backups.');
    expect(ScheduledDatabaseBackup::query()->count())->toBe(0);
});

it('queues a backup of an application database and returns to the backups page of the application', function () {
    $backup = svelteComposeSchedule($this->database, $this->team);

    $this->withHeaders(['X-Inertia' => 'true'])
        ->post("/resources/backups/database/{$this->database->uuid}/schedules/{$backup->uuid}/now")
        ->assertRedirect($this->pagePath);

    Queue::assertPushed(DatabaseBackupJob::class);
});

it('saves the schedule dialog of an application database on the backups page of the application', function () {
    $backup = svelteComposeSchedule($this->database, $this->team);

    $this->withHeaders(['X-Inertia' => 'true', 'X-Inertia-Version' => (string) app(HandleInertiaRequests::class)->version(request())])
        ->post("/resources/backups/database/{$this->database->uuid}/schedules/{$backup->uuid}/toggle")
        ->assertOk()
        ->assertJsonPath('component', 'Resource/ApplicationBackups')
        ->assertJsonPath('props.backup.uuid', $backup->uuid);

    expect($backup->fresh()->enabled)->toBeFalse();
});

it('returns to the backups page of the application after the schedule is deleted', function () {
    $backup = svelteComposeSchedule($this->database, $this->team);

    $this->postJson("/resources/backups/database/{$this->database->uuid}/schedules/{$backup->uuid}/delete", ['password' => 'password'])
        ->assertOk()
        ->assertJsonPath('redirect', $this->pagePath);

    expect(ScheduledDatabaseBackup::query()->whereKey($backup->id)->exists())->toBeFalse();
});

it('does not let a read-only member manage the backups of an application database', function () {
    $backup = svelteComposeSchedule($this->database, $this->team);
    $this->actingAs($this->member);

    $this->postJson("/resources/backups/database/{$this->database->uuid}/schedules", ['frequency' => 'daily'])->assertForbidden();
    $this->post("/resources/backups/database/{$this->database->uuid}/schedules/{$backup->uuid}/now")->assertForbidden();
    $this->get($this->pagePath.'?backup_uuid='.$backup->uuid)->assertForbidden();
    $this->get($this->pagePath)->assertOk()->assertInertia(fn (AssertableInertia $page) => $page->where('databaseCreate', null));
    expect(ScheduledDatabaseBackup::query()->count())->toBe(1);
    Queue::assertNothingPushed();
});

it('does not find the database or the executions of an application of another team', function () {
    $backup = svelteComposeSchedule($this->database, $this->team);
    $intruder = User::factory()->create();
    $otherTeam = Team::factory()->create();
    $intruder->teams()->attach($otherTeam, ['role' => 'owner']);
    $this->actingAs($intruder);
    session(['currentTeam' => $otherTeam]);

    $this->postJson("/resources/backups/database/{$this->database->uuid}/schedules", ['frequency' => 'daily'])->assertNotFound();
    $this->post("/resources/backups/database/{$this->database->uuid}/schedules/{$backup->uuid}/now")->assertNotFound();
    $this->getJson("/resources/volume-backups/application/{$this->application->uuid}/service-executions")->assertNotFound();
    expect(ScheduledDatabaseBackup::query()->count())->toBe(1);
});

it('lists the executions of the database schedules of the application for a team member', function () {
    $backup = svelteComposeSchedule($this->database, $this->team);
    ScheduledDatabaseBackupExecution::create(['scheduled_database_backup_id' => $backup->id, 'status' => 'success', 'database_name' => 'db']);
    $this->actingAs($this->member);

    $this->getJson("/resources/volume-backups/application/{$this->application->uuid}/service-executions")
        ->assertOk()
        ->assertJsonPath('total', 1)
        ->assertJsonPath('executions.0.type', 'Database')
        ->assertJsonPath('executions.0.message', null);
});
