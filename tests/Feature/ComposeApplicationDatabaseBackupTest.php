<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\Project;
use App\Models\ScheduledDatabaseBackup;
use App\Models\Server;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Bus;

uses(RefreshDatabase::class);

beforeEach(function () {
    Bus::fake();
    Server::flushIdentityMap();

    $this->team = Team::factory()->create();
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $project->id]);
});

function composeBackupApplication(string $compose): Application
{
    return Application::factory()->create([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => $compose,
        'environment_id' => test()->environment->id,
        'destination_id' => test()->destination->id,
        'destination_type' => test()->destination->getMorphClass(),
    ])->fresh();
}

function composeBackupSchedule(ServiceDatabase $database): ScheduledDatabaseBackup
{
    return ScheduledDatabaseBackup::create([
        'team_id' => test()->team->id,
        'frequency' => '0 0 * * *',
        'enabled' => true,
        'database_type' => $database->getMorphClass(),
        'database_id' => $database->id,
    ]);
}

const COMPOSE_WITH_POSTGRES = <<<'YAML'
services:
  web:
    image: node:22
  db:
    image: postgres:16
  cache:
    image: redis:7
YAML;

it('creates a backup target for each database container that Coolify can back up', function () {
    $application = composeBackupApplication(COMPOSE_WITH_POSTGRES);

    applicationParser($application);

    $databases = $application->databases()->get();
    expect($databases->pluck('name')->all())->toBe(['db'])
        ->and($databases->first()->image)->toBe('postgres:16')
        ->and($databases->first()->databaseType())->toBe('standalone-postgresql')
        ->and($databases->first()->service_id)->toBeNull()
        ->and($databases->first()->team()->id)->toBe($this->team->id);
});

it('does not create backup targets for a pull request deployment', function () {
    $application = composeBackupApplication(COMPOSE_WITH_POSTGRES);

    applicationParser($application, 1);

    expect($application->databases()->count())->toBe(0);
});

it('keeps the record and its schedule enabled when the database image version changes', function () {
    $application = composeBackupApplication(COMPOSE_WITH_POSTGRES);
    applicationParser($application);
    $database = $application->databases()->firstOrFail();
    $schedule = composeBackupSchedule($database);

    $application->update(['docker_compose_raw' => str_replace('postgres:16', 'postgres:17', COMPOSE_WITH_POSTGRES)]);
    applicationParser($application->fresh());

    expect($application->databases()->pluck('id')->all())->toBe([$database->id])
        ->and($database->fresh()->image)->toBe('postgres:17')
        ->and($schedule->fresh()->enabled)->toBeTrue();
});

it('disables the schedules of a database that the Compose file no longer has, and keeps them for its return', function () {
    $application = composeBackupApplication(COMPOSE_WITH_POSTGRES);
    applicationParser($application);
    $database = $application->databases()->firstOrFail();
    $schedule = composeBackupSchedule($database);

    $application->update(['docker_compose_raw' => "services:\n  web:\n    image: node:22\n"]);
    applicationParser($application->fresh());

    expect($database->fresh()->is_removed_from_compose)->toBeTrue()
        ->and($schedule->fresh()->enabled)->toBeFalse();

    $application->update(['docker_compose_raw' => COMPOSE_WITH_POSTGRES]);
    applicationParser($application->fresh());

    expect($database->fresh()->is_removed_from_compose)->toBeFalse()
        ->and($application->databases()->count())->toBe(1);
});

it('disables the schedules of a database whose image is now another database type', function () {
    $application = composeBackupApplication(COMPOSE_WITH_POSTGRES);
    applicationParser($application);
    $database = $application->databases()->firstOrFail();
    $schedule = composeBackupSchedule($database);

    $application->update(['docker_compose_raw' => str_replace('postgres:16', 'mysql:8', COMPOSE_WITH_POSTGRES)]);
    applicationParser($application->fresh());

    expect($database->fresh()->databaseType())->toBe('standalone-mysql')
        ->and($database->fresh()->is_removed_from_compose)->toBeFalse()
        ->and($schedule->fresh()->enabled)->toBeFalse();
});

it('keeps the schedule enabled when the image reference changes but the database engine stays', function (string $before, string $after) {
    $application = composeBackupApplication(str_replace('postgres:16', $before, COMPOSE_WITH_POSTGRES));
    applicationParser($application);
    $database = $application->databases()->firstOrFail();
    $schedule = composeBackupSchedule($database);

    $application->update(['docker_compose_raw' => str_replace('postgres:16', $after, COMPOSE_WITH_POSTGRES)]);
    applicationParser($application->fresh());

    expect($database->fresh()->image)->toBe($after)
        ->and($schedule->fresh()->enabled)->toBeTrue();
})->with([
    'registry-qualified mysql' => ['mysql:8', 'docker.io/library/mysql:8.4'],
    'mirror of mongo' => ['mongo:7', 'ghcr.io/example/mongo:8'],
    'postgres to postgis' => ['postgres:16', 'postgis/postgis:16-3.4'],
]);

it('classifies an image that a variable sets as Compose resolves it on deploy', function (string $image, ?string $value, ?string $expected) {
    $application = composeBackupApplication("services:\n  db:\n    image: '{$image}'\n");
    if ($value !== null) {
        EnvironmentVariable::create([
            'key' => 'DB_IMAGE',
            'value' => $value,
            'resourceable_type' => Application::class,
            'resourceable_id' => $application->id,
        ]);
    }

    applicationParser($application);

    expect($application->databases()->pluck('image')->all())->toBe($expected === null ? [] : [$expected])
        ->and($application->fresh()->docker_compose_raw)->toContain($image);
})->with([
    'variable value' => ['${DB_IMAGE}', 'postgres:16', 'postgres:16'],
    'default when unset' => ['${DB_IMAGE:-postgres:16}', null, 'postgres:16'],
    'default when empty' => ['${DB_IMAGE:-mysql:8}', '', 'mysql:8'],
    'value wins over default' => ['${DB_IMAGE:-node:22}', 'mariadb:11', 'mariadb:11'],
    'variable tag' => ['postgres:${DB_IMAGE:-16}', null, 'postgres:16'],
    'no value and no default' => ['${DB_IMAGE}', null, null],
    'value that is no database' => ['${DB_IMAGE}', 'node:22', null],
]);
