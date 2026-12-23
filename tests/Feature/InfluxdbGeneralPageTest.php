<?php

use App\Livewire\Project\Database\Influxdb\General;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandaloneInfluxdb;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia;
use Livewire\Livewire;

/*
 * The General page of an InfluxDB database in both UIs (Livewire Influxdb\General and the Svelte section
 * DatabaseGeneralSection): the credentials can change only before the first start, and only users who may update the
 * database see the password and the admin token.
 */

uses(RefreshDatabase::class);

beforeEach(function () {
    config(['constants.ssh.mux_enabled' => false, 'app.maintenance.store' => 'array', 'ui.stack' => 'svelte']);
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0]));
    Process::fake();
    Queue::fake();

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->member = User::factory()->create();
    $this->team->members()->attach($this->owner, ['role' => 'owner']);
    $this->team->members()->attach($this->member, ['role' => 'member']);

    $server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $this->database = create_standalone_influxdb($environment->id, $destination)->fresh();
    $this->parameters = ['project_uuid' => $project->uuid, 'environment_uuid' => $environment->uuid, 'database_uuid' => $this->database->uuid];

    session(['currentTeam' => $this->team]);
});

function influxdbForm(StandaloneInfluxdb $database, array $changes = []): array
{
    return [
        'name' => $database->name,
        'description' => $database->description,
        'image' => $database->image,
        'influxdbAdminUser' => $database->influxdb_admin_user,
        'influxdbAdminPassword' => $database->influxdb_admin_password,
        'influxdbAdminToken' => $database->influxdb_admin_token,
        'influxdbOrg' => $database->influxdb_org,
        'influxdbBucket' => $database->influxdb_bucket,
        ...$changes,
    ];
}

test('the svelte general page saves the influxdb credentials before the first start', function () {
    $this->actingAs($this->owner)
        ->postJson(route('project.database.general.save', $this->parameters), influxdbForm($this->database, [
            'influxdbAdminUser' => 'metrics',
            'influxdbOrg' => 'acme',
            'influxdbBucket' => 'telemetry',
        ]))
        ->assertOk();

    $database = $this->database->fresh();
    expect($database->influxdb_admin_user)->toBe('metrics')
        ->and($database->influxdb_org)->toBe('acme')
        ->and($database->influxdb_bucket)->toBe('telemetry');
});

test('the svelte general page keeps the influxdb credentials after the first start', function () {
    $this->database->forceFill(['started_at' => now()])->save();
    $before = $this->database->fresh();

    $this->actingAs($this->owner)
        ->postJson(route('project.database.general.save', $this->parameters), influxdbForm($before, [
            'name' => 'renamed-influx',
            'influxdbAdminUser' => 'metrics',
            'influxdbAdminToken' => 'a-new-admin-token-value-1234567890',
            'influxdbBucket' => 'telemetry',
        ]))
        ->assertOk();

    $database = $this->database->fresh();
    expect($database->name)->toBe('renamed-influx')
        ->and($database->influxdb_admin_user)->toBe($before->influxdb_admin_user)
        ->and($database->influxdb_admin_token)->toBe($before->influxdb_admin_token)
        ->and($database->influxdb_bucket)->toBe($before->influxdb_bucket);
});

test('the livewire general page keeps the influxdb credentials after the first start', function () {
    $this->database->forceFill(['started_at' => now()])->save();
    $before = $this->database->fresh();

    Livewire::actingAs($this->owner)
        ->test(General::class, ['database' => $before])
        ->set('name', 'renamed-influx')
        ->set('influxdbOrg', 'other_org')
        ->call('submit')
        ->assertHasNoErrors();

    $database = $this->database->fresh();
    expect($database->name)->toBe('renamed-influx')
        ->and($database->influxdb_org)->toBe($before->influxdb_org);
});

test('the svelte general page hides the influxdb password and admin token from a member', function () {
    $this->actingAs($this->member)
        ->get(route('project.database.configuration', $this->parameters))
        ->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page
            ->where('sectionProps.kind', 'influxdb')
            ->where('sectionProps.hidden', true)
            ->where('sectionProps.values.influxdbAdminUser', $this->database->influxdb_admin_user)
            ->where('sectionProps.values.influxdbAdminPassword', '')
            ->where('sectionProps.values.influxdbAdminToken', '')
            ->where('sectionProps.connection.label', 'InfluxDB')
            ->where('sectionProps.connection.ssl', null));
});

test('the svelte general page shows the influxdb password and admin token to an owner', function () {
    $this->actingAs($this->owner)
        ->get(route('project.database.configuration', $this->parameters))
        ->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page
            ->where('sectionProps.hidden', false)
            ->where('sectionProps.values.influxdbAdminPassword', $this->database->influxdb_admin_password)
            ->where('sectionProps.values.influxdbAdminToken', $this->database->influxdb_admin_token));
});

test('a member cannot save the influxdb general page', function () {
    $this->actingAs($this->member)
        ->postJson(route('project.database.general.save', $this->parameters), influxdbForm($this->database, ['name' => 'by-member']))
        ->assertForbidden();

    expect($this->database->fresh()->name)->not->toBe('by-member');
});

test('influxdb has no ssl settings on the svelte general page', function () {
    $this->actingAs($this->owner)
        ->postJson(route('project.database.general.ssl', $this->parameters), ['enableSsl' => true])
        ->assertNotFound();

    expect((bool) $this->database->fresh()->enable_ssl)->toBeFalse();
});

test('the svelte backup schedule of an influxdb backs up its bucket', function () {
    $this->actingAs($this->owner)
        ->postJson("/resources/backups/database/{$this->database->uuid}/schedules", ['frequency' => 'daily'])
        ->assertOk();
    $backup = $this->database->scheduledBackups()->sole();
    expect($backup->databases_to_backup)->toBe($this->database->influxdb_bucket);

    $this->actingAs($this->owner)
        ->followingRedirects()
        ->get(route('project.database.backup.index', $this->parameters).'/'.$backup->uuid)
        ->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page
            ->where('backup.uuid', $backup->uuid)
            ->where('backup.selection.label', 'Bucket to back up'));
});
