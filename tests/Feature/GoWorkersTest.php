<?php

use App\Livewire\Settings\Workers;
use App\Models\AuditEvent;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Once;
use Inertia\Testing\AssertableInertia;
use Livewire\Livewire;
use Tests\Support\FakeGoWorkersRedis;

uses(RefreshDatabase::class);

const GO_WORKER_NODE = [
    'id' => 'n1', 'host' => 'coolify-a', 'version' => '4.9.0', 'state' => 'running', 'scheduler' => true,
    'started_at' => 1798106400, 'seen_at' => 1798110065,
    'pools' => [['name' => 'deployments', 'queues' => ['deployments'], 'slots' => 4, 'busy' => 1]],
    'jobs' => [['id' => 'j1', 'class' => 'App\\Jobs\\ApplicationDeploymentJob', 'queue' => 'deployments', 'attempt' => 2, 'started_at' => 1798110000]],
];

beforeEach(function () {
    config(['cache.default' => 'array', 'session.driver' => 'array', 'app.maintenance.store' => 'array']);
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true, 'is_mcp_server_enabled' => true]);
    Once::flush();
    $this->rootTeam = Team::factory()->create(['id' => 0, 'show_boarding' => false, 'is_mcp_server_enabled' => true]);
    Server::factory()->create(['id' => 0, 'team_id' => 0]);
    $this->travelTo('@1798110068');
});

function goWorkersUser(string $who): ?User
{
    if ($who === 'guest') {
        return null;
    }
    [$team, $role] = match ($who) {
        'instance admin' => [test()->rootTeam, 'admin'],
        'root team member' => [test()->rootTeam, 'member'],
        'other team owner' => [Team::factory()->create(['show_boarding' => false, 'is_mcp_server_enabled' => true]), 'owner'],
    };
    $user = User::factory()->create();
    $team->members()->attach($user->id, ['role' => $role]);
    test()->actingAs($user);
    session(['currentTeam' => $team]);

    return $user->fresh();
}

function goWorkersToken(string $who): string
{
    $token = goWorkersUser($who)->createToken('workers', ['read'])->plainTextToken;
    auth()->forgetGuards();

    return $token;
}

function goWorkersMcp(string $token, string $method, array $params = []): string
{
    return test()->withToken($token)->withHeader('Accept', 'application/json, text/event-stream')
        ->postJson('/mcp', ['jsonrpc' => '2.0', 'id' => 1, 'method' => $method, 'params' => (object) $params])->getContent();
}

test('the API gives an instance admin the nodes in order and every Go queue', function () {
    $node = fn (string $id, string $host, int $startedAt): array => ['id' => $id, 'host' => $host, 'started_at' => $startedAt] + GO_WORKER_NODE;
    // "10" and "9" are in the order of the text, not of the number.
    $nodes = [$node('n4', '9', 1), $node('n3', '10', 5), $node('n2', '10', 5), $node('n1', '10', 7), $node('n0', '10', 4)];
    FakeGoWorkersRedis::use($nodes, [3, 2, 1]);

    $response = $this->withToken(goWorkersToken('instance admin'))->getJson('/api/v1/workers')->assertOk();

    expect($response->json('nodes'))->toBe([$nodes[4], $nodes[2], $nodes[1], $nodes[3], $nodes[0]])
        ->and($response->json('queues'))->toBe(array_map(
            fn (string $name): array => ['name' => $name, 'waiting' => 3, 'delayed' => 2, 'running' => 1],
            ['inbox', 'high', 'deployments', 'crons', 'webhooks', 'sentinel', 'default', 'maintenance'],
        ));
});

test('the API refuses everybody else', function (string $who, int $status, string $message) {
    FakeGoWorkersRedis::use([GO_WORKER_NODE]);

    $request = $who === 'guest' ? $this : $this->withToken(goWorkersToken($who));

    $request->getJson('/api/v1/workers')->assertStatus($status)->assertJsonPath('message', $message)->assertJsonMissingPath('nodes');
})->with([
    ['root team member', 403, 'You are not authorized to perform this action.'],
    ['other team owner', 403, 'Workers require a root-team API token.'],
    ['guest', 401, 'Unauthenticated.'],
]);

test('the page shows an instance admin the nodes, running jobs and queues', function () {
    FakeGoWorkersRedis::use([GO_WORKER_NODE], [7, 0, 0]);
    goWorkersUser('instance admin');

    Livewire::test(Workers::class)
        ->assertOk()
        ->assertSeeInOrder([
            'coolify-a', '4.9.0', 'Running', 'Yes', '2026-12-24 10:00:00 UTC', '3s ago', 'deployments', '1 / 4',
            'ApplicationDeploymentJob', 'deployments', '2', '1m 5s', 'coolify-a',
        ])
        ->set('tab', 'queues')->assertDontSee('ApplicationDeploymentJob')->assertSeeInOrder([
            'inbox', '7', 'maintenance',
        ]);
});

test('the page says that Horizon runs all jobs when no Go worker is active', function () {
    FakeGoWorkersRedis::use();
    goWorkersUser('instance admin');

    Livewire::test(Workers::class)->assertSee('No Go worker is active')->assertSee('Horizon runs all jobs.')->assertSee('No running jobs');
});

test('the Svelte page gets the same data as the API', function () {
    config(['ui.stack' => 'svelte']);
    FakeGoWorkersRedis::use([GO_WORKER_NODE], [7, 0, 0]);
    goWorkersUser('instance admin');

    $this->get('/settings/workers')->assertInertia(fn (AssertableInertia $page) => $page
        ->component('Settings/Workers')
        ->where('title', 'Workers | Coolify')
        ->where('workers.nodes', [GO_WORKER_NODE])
        ->where('workers.queues.0', ['name' => 'inbox', 'waiting' => 7, 'delayed' => 0, 'running' => 0]));
});

test('both pages refuse everybody else', function (string $who, string $target, string $ui) {
    config(['ui.stack' => $ui]);
    FakeGoWorkersRedis::use([GO_WORKER_NODE]);
    goWorkersUser($who);

    $this->get('/settings/workers')->assertRedirect($target)->assertDontSee('coolify-a');
})->with([['root team member', '/'], ['other team owner', '/'], ['guest', '/login']])->with(['livewire', 'svelte']);

test('an open page stops for a user who is no longer an instance admin', function () {
    FakeGoWorkersRedis::use([GO_WORKER_NODE]);
    $user = goWorkersUser('instance admin');
    $page = Livewire::test(Workers::class)->assertSee('coolify-a');

    $this->rootTeam->members()->updateExistingPivot($user->id, ['role' => 'member']);
    $this->actingAs($user->fresh());

    $page->call('$refresh')->assertForbidden();
});

test('the MCP tool gives an instance admin the same data', function () {
    FakeGoWorkersRedis::use([GO_WORKER_NODE], [7, 0, 0]);
    $token = goWorkersToken('instance admin');

    expect(goWorkersMcp($token, 'tools/list'))->toContain('"list_workers"');
    $result = json_decode(goWorkersMcp($token, 'tools/call', ['name' => 'list_workers', 'arguments' => ['action' => 'list']]), true);
    $data = json_decode($result['result']['content'][0]['text'], true)['data'];

    expect($data['nodes'])->toBe([GO_WORKER_NODE])
        ->and($data['queues'][0])->toBe(['name' => 'inbox', 'waiting' => 7, 'delayed' => 0, 'running' => 0]);
});

test('the MCP tool does not exist for other tokens', function (string $who) {
    FakeGoWorkersRedis::use([GO_WORKER_NODE]);
    $token = goWorkersToken($who);

    expect(goWorkersMcp($token, 'tools/list'))->toContain('"get_current_team"')->not->toContain('"list_workers"')
        ->and(goWorkersMcp($token, 'tools/call', ['name' => 'list_workers', 'arguments' => ['action' => 'list']]))->not->toContain('coolify-a');
})->with(['root team member', 'other team owner']);

test('an instance admin sees, retries and deletes failed jobs on the Classic page', function () {
    FakeGoWorkersRedis::use();
    goWorkersUser('instance admin');
    foreach (['first' => 'RetriedJob', 'second' => 'DeletedJob'] as $uuid => $class) {
        DB::table('failed_jobs')->insert(['uuid' => $uuid, 'connection' => 'sync', 'queue' => 'default', 'payload' => json_encode(['displayName' => "App\\Jobs\\{$class}"]), 'exception' => "It failed.\n#0 trace", 'failed_at' => now()]);
    }

    Livewire::withQueryParams(['tab' => 'failed'])->test(Workers::class)
        ->assertSeeInOrder(['DeletedJob', 'It failed.', 'RetriedJob'])
        ->assertDontSee('#0 trace')
        ->call('showFailedJob', 'second')->assertSee('#0 trace')
        ->set('failedJobOpen', false)->assertDontSee('#0 trace')
        ->call('retryFailedJob', 'first')->assertDispatched('success')
        ->call('deleteFailedJob', 'second')->assertDispatched('success')
        ->call('retryFailedJob', 'second')->assertDispatched('error');

    expect(DB::table('failed_jobs')->count())->toBe(0)
        ->and(AuditEvent::query()->pluck('event')->all())->toContain('ui.failed_job.retried', 'ui.failed_job.deleted');
});

test('the Classic page shows 10 failed jobs on each page', function () {
    FakeGoWorkersRedis::use();
    goWorkersUser('instance admin');
    foreach (range(1, 11) as $number) {
        DB::table('failed_jobs')->insert(['uuid' => "job-{$number}", 'connection' => 'sync', 'queue' => 'default', 'payload' => json_encode(['displayName' => sprintf('App\\Jobs\\Failed%02dJob', $number)]), 'exception' => 'It failed.', 'failed_at' => now()]);
    }

    Livewire::withQueryParams(['tab' => 'failed'])->test(Workers::class)
        ->assertSeeInOrder(['Failed11Job', 'Failed02Job'])->assertDontSee('Failed01Job')
        ->call('nextPage')->assertSee('Failed01Job')->assertDontSee('Failed02Job')
        // The last job of the page goes away, so the page before it opens.
        ->call('deleteFailedJob', 'job-1')->assertSeeInOrder(['Failed11Job', 'Failed02Job']);
});

test('an instance admin pauses and continues a worker on the Classic page', function () {
    FakeGoWorkersRedis::use([GO_WORKER_NODE]);
    goWorkersUser('instance admin');

    $page = Livewire::test(Workers::class)->call('pauseWorker', 'coolify-a')->assertDispatched('success');
    expect(FakeGoWorkersRedis::$pauses)->toBe(['go-workers:paused:coolify-a' => 604800]);

    $page->call('continueWorker', 'coolify-a')->assertDispatched('success')
        ->call('pauseWorker', 'missing')->assertDispatched('error');
    expect(FakeGoWorkersRedis::$pauses)->toBe([])
        ->and(AuditEvent::query()->pluck('event')->all())->toContain('ui.worker.paused', 'ui.worker.continued');
});

test('a worker is safe to restart only when each process of its host is paused without jobs', function (array $nodes, bool $safe) {
    FakeGoWorkersRedis::use(array_map(fn (array $node, int $id): array => [...GO_WORKER_NODE, 'id' => "n{$id}", ...$node], $nodes, array_keys($nodes)));
    goWorkersUser('instance admin');

    $page = Livewire::test(Workers::class);
    $safe ? $page->assertSee('Safe to restart') : $page->assertDontSee('Safe to restart');
})->with([
    'running without jobs' => [[['jobs' => []]], false],
    'paused with a job' => [[['state' => 'paused']], false],
    'paused without jobs' => [[['state' => 'paused', 'jobs' => []]], true],
    'second process with a job' => [[['state' => 'paused', 'jobs' => []], ['state' => 'stopping']], false],
]);

test('the Classic page shows the queued jobs in pages of 10', function () {
    $jobs = array_map(fn (int $number): array => ["q{$number}", sprintf('App\\Jobs\\Queued%02dJob', $number), 1798110003, 0], range(1, 11));
    FakeGoWorkersRedis::use([], [11, 0, 0], $jobs);
    goWorkersUser('instance admin');

    Livewire::withQueryParams(['tab' => 'queued'])->test(Workers::class)
        ->assertSeeInOrder(['Queued01Job', 'inbox', '2026-12-24 11:00:03 UTC', 'Waiting 1m 5s', 'Queued10Job'])->assertDontSee('Queued11Job')
        ->call('nextPage', 'queuedPage')->assertSeeInOrder(['Queued11Job', 'Waiting 1m 5s'])->assertDontSee('Queued01Job');
});

test('the Classic page shows the delayed jobs and the schedule', function () {
    $event = fn (string $name, ?int $nextRunAt): array => ['name' => $name, 'cron' => '0 * * * *', 'timezone' => 'Europe/Budapest', 'next_run_at' => $nextRunAt];
    FakeGoWorkersRedis::use([], [0, 1, 0], [['d1', 'App\\Jobs\\PullChangelog', 1798110003, 1798110098]], [$event('App\\Jobs\\CheckForUpdatesJob', 1798110128), $event('uploads:clear', null)]);
    goWorkersUser('instance admin');

    Livewire::withQueryParams(['tab' => 'delayed'])->test(Workers::class)->assertSeeInOrder([
        'PullChangelog', 'inbox', '2026-12-24 11:01:38 UTC', 'Starts in 30s',
    ])->assertDontSee('CheckForUpdatesJob');
    Livewire::withQueryParams(['tab' => 'schedule'])->test(Workers::class)->assertDontSee('PullChangelog')->assertSeeInOrder([
        'CheckForUpdatesJob', '0 * * * *', 'Europe/Budapest', '2026-12-24 11:02:08 UTC', 'Starts in 1m 0s', 'uploads:clear', 'Never',
    ]);
});

test('the Classic page opens the running jobs for an unknown list', function () {
    FakeGoWorkersRedis::use([GO_WORKER_NODE]);
    goWorkersUser('instance admin');

    Livewire::withQueryParams(['tab' => 'missing'])->test(Workers::class)->assertSee('ApplicationDeploymentJob');
});
