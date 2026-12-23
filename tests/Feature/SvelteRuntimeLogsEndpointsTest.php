<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Process;
use Inertia\Testing\AssertableInertia;

/*
 * The JSON endpoints of the Svelte runtime logs page (Web\Resource\ResourceLogsController): raw export for team
 * admins, and the Sentinel archives of removed containers.
 */

uses(RefreshDatabase::class);

const SVELTE_LOGS_CANARY = 'svelte-logs-canary-secret-value';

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
    $this->application = Application::factory()->create([
        'environment_id' => $this->environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    EnvironmentVariable::query()->create([
        'key' => 'LOG_CANARY',
        'value' => SVELTE_LOGS_CANARY,
        'resourceable_type' => $this->application->getMorphClass(),
        'resourceable_id' => $this->application->id,
        'is_preview' => false,
    ]);
    $this->container = $this->application->uuid.'-123';
    $this->runningContainers = [$this->container];
    $this->archiveList = '';

    Process::fake(function (PendingProcess $process) {
        $script = remoteProcessScript($process);
        if (str_contains($script, 'container-logs') && str_contains($script, 'find ')) {
            return Process::result(output: $this->archiveList);
        }
        if (str_contains($script, 'docker logs') || str_contains($script, 'cat ')) {
            return Process::result(output: '2026-10-27T10:00:00.000000000Z token='.SVELTE_LOGS_CANARY);
        }

        return Process::result(output: collect($this->runningContainers)->map(fn (string $name) => json_encode([
            'ID' => 'cccccccccccc',
            'Names' => $name,
            'State' => 'running',
            'Labels' => 'coolify.applicationUuid='.$this->application->uuid,
        ]))->implode("\n"));
    });
});

function svelteLogsUrl(string $action, Application $application): string
{
    return route("resource.logs.{$action}", ['type' => 'application', 'uuid' => $application->uuid]);
}

it('exports raw runtime logs for a team admin only when hide secrets is off', function () {
    $params = ['server' => $this->server->uuid, 'container' => $this->container, 'lines' => 100];

    expect($this->postJson(svelteLogsUrl('copy', $this->application), $params)->assertOk()->json('logs'))
        ->not->toContain(SVELTE_LOGS_CANARY)
        ->and($this->postJson(svelteLogsUrl('copy', $this->application), [...$params, 'hide_secrets' => false])->json('logs'))
        ->toContain(SVELTE_LOGS_CANARY)
        ->and($this->postJson(svelteLogsUrl('download', $this->application), [...$params, 'hide_secrets' => false])->json('logs'))
        ->toContain(SVELTE_LOGS_CANARY);
});

it('redacts the export of a member with write access who turns off hide secrets', function () {
    $member = User::factory()->create();
    $member->teams()->attach($this->team, ['role' => 'member', 'access' => json_encode([
        ['scope' => 'environment', 'uuid' => $this->environment->uuid, 'levels' => ['read', 'write']],
    ])]);
    $this->actingAs($member);
    $params = ['server' => $this->server->uuid, 'container' => $this->container, 'lines' => 100, 'hide_secrets' => false];

    expect($this->postJson(svelteLogsUrl('copy', $this->application), $params)->assertOk()->json('logs'))
        ->toContain('token=')
        ->not->toContain(SVELTE_LOGS_CANARY)
        ->and($this->postJson(svelteLogsUrl('download', $this->application), $params)->json('logs'))
        ->not->toContain(SVELTE_LOGS_CANARY);
});

it('selects the newest archive of a removed container when no container runs', function () {
    $this->runningContainers = [];
    $this->archiveList = "1790000000.0 app-a.aaaaaaaaaaaa.log\n1790000900.0 app-b.bbbbbbbbbbbb.log\n";

    $response = $this->postJson(svelteLogsUrl('targets', $this->application))->assertOk();

    expect($response->json('hasArchives'))->toBeTrue()
        ->and($response->json('archive.value'))->toBe($this->server->uuid.'/app-b.bbbbbbbbbbbb.log')
        ->and($response->json('archive.container'))->toBe('app-b')
        ->and(array_column($response->json('archiveOptions'), 'label'))->toBe(['app-b', 'app-a']);
});

it('lists current containers first and keeps them selected while containers run', function () {
    $this->archiveList = "1790000900.0 app-b.bbbbbbbbbbbb.log\n";

    $response = $this->postJson(svelteLogsUrl('targets', $this->application))->assertOk();

    expect($response->json('archive'))->toBeNull()
        ->and(array_column($response->json('archiveOptions'), 'value'))->toBe(['', $this->server->uuid.'/app-b.bbbbbbbbbbbb.log']);
});

it('reads a removed container from its listed archive file, not from docker logs', function () {
    $this->archiveList = "1790000900.0 app-b.bbbbbbbbbbbb.log\n";

    $logs = $this->postJson(svelteLogsUrl('read', $this->application), ['archive' => $this->server->uuid.'/app-b.bbbbbbbbbbbb.log', 'lines' => 50])
        ->assertOk()->json('logs');

    expect($logs)->toContain(SVELTE_LOGS_CANARY);
    $path = "/data/coolify/sentinel/container-logs/{$this->application->uuid}/app-b.bbbbbbbbbbbb.log";
    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), "cat '{$path}.1' '{$path}' 2>/dev/null | tail -n 50"));
    Process::assertDidntRun(fn ($process) => str_contains(remoteProcessScript($process), 'docker logs'));
});

it('refuses an archive that the archive of the resource does not list', function (string $file) {
    $this->archiveList = "1790000900.0 app-b.bbbbbbbbbbbb.log\n";

    $this->postJson(svelteLogsUrl('read', $this->application), ['archive' => $this->server->uuid.'/'.$file])
        ->assertOk()->assertJsonPath('logs', 'Unauthorized.');
    expect($this->postJson(svelteLogsUrl('copy', $this->application), ['archive' => $this->server->uuid.'/'.$file])->json('logs'))->toBe('');

    Process::assertDidntRun(fn ($process) => str_contains(remoteProcessScript($process), 'cat '));
})->with([
    'not listed' => 'other.dddddddddddd.log',
    'path traversal' => '../../etc/passwd',
]);

it('refuses an archive on a server of another team', function () {
    $this->archiveList = "1790000900.0 app-b.bbbbbbbbbbbb.log\n";
    $otherServer = Server::factory()->create(['team_id' => Team::factory()->create()->id]);

    $this->postJson(svelteLogsUrl('read', $this->application), ['archive' => $otherServer->uuid.'/app-b.bbbbbbbbbbbb.log'])
        ->assertOk()->assertJsonPath('logs', 'Unauthorized.');

    Process::assertDidntRun(fn ($process) => str_contains(remoteProcessScript($process), 'cat '));
});

it('shows runtime logs of a coolify.json resource to a team admin', function () {
    EnvironmentConfigLink::factory()->create(['environment_id' => $this->environment->id]);
    $project = $this->environment->project;

    $this->get("/project/{$project->uuid}/environment/{$this->environment->uuid}/application/{$this->application->uuid}/logs")
        ->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page
            ->component('Resource/Logs')
            ->where('canReadLogs', true)
            ->where('canExportRawLogs', true));
});
