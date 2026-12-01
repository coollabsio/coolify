<?php

use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Schema;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    Server::flushIdentityMap();

    $team = Team::factory()->create();
    $server = Server::factory()->create(['team_id' => $team->id]);
    $this->destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $project->id]);
});

function postgresqlImageColumnDefault(): string
{
    $default = collect(Schema::getColumns('standalone_postgresqls'))->firstWhere('name', 'image')['default'];

    return trim(explode('::', $default)[0], "'\"");
}

it('creates a new PostgreSQL database with PostgreSQL 19 unless an image is given', function () {
    $default = create_standalone_postgresql($this->environment->id, $this->destination);
    $chosen = create_standalone_postgresql($this->environment->id, $this->destination, databaseImage: 'postgres:18-alpine');

    expect($default->fresh()->image)->toBe('postgres:19-alpine')
        ->and($chosen->fresh()->image)->toBe('postgres:18-alpine');
});

it('changes only the column default, so existing databases keep their image', function () {
    $migration = require database_path('migrations/2026_11_27_191817_update_standalone_postgresql_default_image_to_19.php');
    $migration->down();
    $existing = create_standalone_postgresql($this->environment->id, $this->destination, databaseImage: 'postgres:18-alpine');

    expect(postgresqlImageColumnDefault())->toBe('postgres:18-alpine');

    $migration->up();

    expect(postgresqlImageColumnDefault())->toBe('postgres:19-alpine')
        ->and($existing->fresh()->image)->toBe('postgres:18-alpine');

    $migration->down();

    expect(postgresqlImageColumnDefault())->toBe('postgres:18-alpine')
        ->and($existing->fresh()->image)->toBe('postgres:18-alpine');
});
