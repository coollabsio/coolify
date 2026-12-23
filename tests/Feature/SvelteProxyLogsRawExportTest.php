<?php

use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceDatabase;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Inertia\Testing\AssertableInertia;

/*
 * The copy and download endpoints of the Svelte log viewers outside the resource Logs page (database proxy, server
 * proxy, service database proxy, Sentinel): like Livewire GetLogs, they export raw logs only for team admins who turn off "Hide secrets".
 */

uses(RefreshDatabase::class);

const PROXY_LOGS_DB_PASSWORD = 'proxy-logs-db-password-canary';

const PROXY_LOGS_AUTH_CANARY = 'proxy-logs-authorization-canary';

beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::forceCreate(['id' => 0]);
    config()->set('app.maintenance.store', 'array');
    config()->set('ui.stack', 'svelte');

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->owner->teams()->attach($this->team, ['role' => 'owner']);
    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);

    $server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $server->settings->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
    $this->server = Server::with('settings')->findOrFail($server->id);
    $destination = $this->server->standaloneDockers()->firstOrFail();
    $this->environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $this->team->id])->id]);
    $this->database = StandalonePostgresql::create([
        'name' => 'proxy-logs-pg',
        'image' => 'postgres:16-alpine',
        'postgres_user' => 'postgres',
        'postgres_password' => PROXY_LOGS_DB_PASSWORD,
        'postgres_db' => 'postgres',
        'is_public' => true,
        'public_port' => 54321,
        'environment_id' => $this->environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);

    Process::fake(fn () => Process::result(output: '2026-10-27T10:00:00.000000000Z password '.PROXY_LOGS_DB_PASSWORD
        ."\n2026-10-27T10:00:01.000000000Z Authorization: Basic ".PROXY_LOGS_AUTH_CANARY));
});

function proxyLogsDatabaseUrl(StandalonePostgresql $database, string $action): string
{
    return route("project.database.general.proxy-logs.{$action}", [
        'project_uuid' => $database->environment->project->uuid,
        'environment_uuid' => $database->environment->uuid,
        'database_uuid' => $database->uuid,
    ]);
}

function actAsMemberWithWriteAccess(object $test): void
{
    $member = User::factory()->create();
    $member->teams()->attach($test->team, ['role' => 'member', 'access' => json_encode([
        ['scope' => 'environment', 'uuid' => $test->environment->uuid, 'levels' => ['read', 'write']],
    ])]);
    $test->actingAs($member);
}

it('exports raw database proxy logs for a team admin only when hide secrets is off', function (string $action) {
    $url = proxyLogsDatabaseUrl($this->database, $action);

    expect($this->postJson($url, ['lines' => 100])->assertOk()->json('logs'))
        ->toContain('password ')
        ->not->toContain(PROXY_LOGS_DB_PASSWORD)
        ->and($this->postJson($url, ['lines' => 100, 'hide_secrets' => false])->assertOk()->json('logs'))
        ->toContain(PROXY_LOGS_DB_PASSWORD)
        ->toContain(PROXY_LOGS_AUTH_CANARY);
})->with(['copy', 'download']);

it('redacts the database proxy log export of a member with write access who turns off hide secrets', function (string $action) {
    actAsMemberWithWriteAccess($this);

    expect($this->postJson(proxyLogsDatabaseUrl($this->database, $action), ['lines' => 100, 'hide_secrets' => false])->assertOk()->json('logs'))
        ->toContain('password ')
        ->not->toContain(PROXY_LOGS_DB_PASSWORD)
        ->not->toContain(PROXY_LOGS_AUTH_CANARY);
})->with(['copy', 'download']);

it('rejects a hide secrets value that is not a boolean', function () {
    $this->postJson(proxyLogsDatabaseUrl($this->database, 'copy'), ['hide_secrets' => 'nope'])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('hide_secrets');
});

it('exports raw server proxy and Sentinel logs for a team admin only when hide secrets is off', function (string $route) {
    $url = route($route, ['uuid' => $this->server->uuid]);

    expect($this->postJson($url, ['lines' => 100])->assertOk()->json('logs'))
        ->toContain('Authorization: ')
        ->not->toContain(PROXY_LOGS_AUTH_CANARY)
        ->and($this->postJson($url, ['lines' => 100, 'hide_secrets' => false])->assertOk()->json('logs'))
        ->toContain(PROXY_LOGS_AUTH_CANARY);
})->with([
    'server.proxy-logs.copy',
    'server.proxy-logs.download',
    'server.sentinel-logs.copy',
    'server.sentinel-logs.download',
]);

it('gives a member no server proxy or Sentinel logs, also with hide secrets off', function (string $route) {
    actAsMemberWithWriteAccess($this);

    $this->postJson(route($route, ['uuid' => $this->server->uuid]), ['lines' => 100, 'hide_secrets' => false])
        ->assertForbidden()
        ->assertDontSee(PROXY_LOGS_AUTH_CANARY);
})->with([
    'server.proxy-logs.copy',
    'server.proxy-logs.download',
    'server.sentinel-logs.copy',
    'server.sentinel-logs.download',
]);

function proxyLogsServiceDatabase(object $test): ServiceDatabase
{
    $destination = $test->server->standaloneDockers()->firstOrFail();
    $service = Service::factory()->create([
        'environment_id' => $test->environment->id,
        'server_id' => $test->server->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'docker_compose_raw' => "services:\n  postgres:\n    image: postgres:17-alpine\n",
    ]);
    $service->environment_variables()->create(['key' => 'SERVICE_PASSWORD_POSTGRES', 'value' => PROXY_LOGS_DB_PASSWORD]);

    return ServiceDatabase::create(['name' => 'postgres', 'service_id' => $service->id, 'image' => 'postgres:17-alpine', 'is_public' => true, 'public_port' => 54322]);
}

function proxyLogsServiceUrl(ServiceDatabase $database, string $action): string
{
    return route("project.service.stack.proxy-logs.{$action}", [
        'project_uuid' => $database->service->environment->project->uuid,
        'environment_uuid' => $database->service->environment->uuid,
        'service_uuid' => $database->service->uuid,
        'stack_service_uuid' => $database->uuid,
    ]);
}

it('offers raw export of the service database proxy logs to a team admin on the service page', function () {
    $database = proxyLogsServiceDatabase($this);

    $this->get(route('project.service.configuration', [
        'project_uuid' => $this->environment->project->uuid,
        'environment_uuid' => $this->environment->uuid,
        'service_uuid' => $database->service->uuid,
    ]))->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->where('sectionProps.resources.0.settings.proxyLogs.canExportRawLogs', true));
});

it('exports raw service database proxy logs only for a team admin who turns off hide secrets', function (string $action) {
    $url = proxyLogsServiceUrl(proxyLogsServiceDatabase($this), $action);

    expect($this->postJson($url, ['lines' => 100])->assertOk()->json('logs'))
        ->not->toContain(PROXY_LOGS_DB_PASSWORD)
        ->and($this->postJson($url, ['lines' => 100, 'hide_secrets' => false])->assertOk()->json('logs'))
        ->toContain(PROXY_LOGS_DB_PASSWORD);

    actAsMemberWithWriteAccess($this);

    expect($this->postJson($url, ['lines' => 100, 'hide_secrets' => false])->assertOk()->json('logs'))
        ->toContain('password ')
        ->not->toContain(PROXY_LOGS_DB_PASSWORD);
})->with(['copy', 'download']);
