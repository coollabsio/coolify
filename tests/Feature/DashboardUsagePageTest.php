<?php

use App\Livewire\Fleet\Usage;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use App\Services\Dashboard\ServerUsage;
use App\Services\SentinelMetricsClient;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Inertia\Testing\AssertableInertia;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->travelTo(now()->setDateTime(2026, 12, 20, 12, 0, 0));
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->updateOrCreate(['id' => 0], []));
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    $this->privateKey = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $this->withoutVite();
    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
});

function usageServer(Team $team, PrivateKey $key, string $name, array $settings = []): Server
{
    $server = Server::factory()->create(['team_id' => $team->id, 'private_key_id' => $key->id, 'name' => $name]);
    $server->settings->forceFill(['is_reachable' => true, 'is_usable' => true, ...$settings])->saveQuietly();

    return $server->fresh();
}

/** A Sentinel report of a server: disk 95% (over the default alert at 80%), CPU 1 h avg 40% with peak 75%. */
function rememberUsageReport(Server $server): void
{
    ServerUsage::rememberSummary($server, ['cpu' => 40.0, 'memUsed' => 1073741824, 'memTotal' => 4294967296, 'diskPercent' => 95.0, 'load1' => 1.0, 'load15' => 6.5]);
    ServerUsage::rememberHostUsage($server, ['windowSeconds' => 3600, 'cpuCount' => 4, 'cpuAvg' => 40.0, 'cpuMax' => 75.0, 'memAvg' => 20.0, 'memMax' => 30.0]);
}

it('shows the stored usage of the servers of the session team on the Svelte page', function () {
    config()->set('ui.stack', 'svelte');
    $reporting = usageServer($this->team, $this->privateKey, 'reporting', ['is_metrics_enabled' => true]);
    rememberUsageReport($reporting);
    usageServer($this->team, $this->privateKey, 'offline', ['is_reachable' => false]);
    usageServer(Team::factory()->create(), $this->privateKey, 'foreign');

    $this->get('/dashboard/usage?search=rep&statuses[]=needs_attention&statuses[]=bogus')
        ->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page->component('Fleet/Usage')
            ->where('filters.search', 'rep')
            ->where('filters.statuses', ['needs_attention'])
            ->where('urls.live', '/dashboard/usage/live')
            ->where('usage.hasServers', true)
            ->has('usage.rows', 2)
            ->where('usage.rows.1.name', 'reporting')
            ->where('usage.rows.1.status', 'needs_attention')
            ->where('usage.rows.1.pending', true)
            ->where('usage.rows.1.cpu.text', '40%')
            ->where('usage.rows.1.cpu.detail', '1 h avg · peak 75%')
            ->where('usage.rows.1.memory.text', '25%')
            ->where('usage.rows.1.memory.tooltip', '1 GB / 4 GB · Reported by Sentinel 0 seconds ago')
            ->where('usage.rows.1.disk.text', '95%')
            ->where('usage.rows.1.disk.detail', 'Alert at 80%')
            ->where('usage.rows.1.load', ['text' => '6.50 / 4 cores', 'over' => true, 'tooltip' => 'Load average of the last 15 minutes, higher than the CPU count'])
            ->where('usage.rows.1.action', ['label' => 'Metrics', 'href' => '/metrics?server='.$reporting->uuid])
            ->where('usage.rows.0.name', 'offline')
            ->where('usage.rows.0.status', 'unreachable')
            ->where('usage.rows.0.pending', false)
            ->where('usage.rows.0.action', ['label' => 'Turn on metrics', 'href' => '/server/'.Server::query()->where('name', 'offline')->value('uuid').'/sentinel']));
});

it('reads the usage of a server with an older Sentinel over SSH in the live read', function () {
    $server = usageServer($this->team, $this->privateKey, 'old-sentinel', ['is_metrics_enabled' => true]);
    app()->bind(SentinelMetricsClient::class, fn ($app, array $parameters) => new class($parameters['server']) extends SentinelMetricsClient
    {
        public function summary(): ?array
        {
            return ['cpu' => 10.0, 'memUsed' => 512, 'memTotal' => 1024, 'diskPercent' => 30.0, 'load1' => 0.1, 'load15' => 0.25];
        }

        public function hostUsage(): ?array
        {
            return ['windowSeconds' => 3600, 'cpuCount' => 2, 'cpuAvg' => 12.0, 'cpuMax' => 20.0, 'memAvg' => 50.0, 'memMax' => 55.0];
        }
    });

    $this->getJson('/dashboard/usage/live')
        ->assertOk()
        ->assertJsonPath('rows.0.uuid', $server->uuid)
        ->assertJsonPath('rows.0.status', 'healthy')
        ->assertJsonPath('rows.0.pending', false)
        ->assertJsonPath('rows.0.cpu.text', '12%')
        ->assertJsonPath('rows.0.cpu.tooltip', 'Read now')
        ->assertJsonPath('rows.0.memory.text', '50%')
        ->assertJsonPath('rows.0.disk.text', '30%')
        ->assertJsonPath('rows.0.load.text', '0.25 / 2 cores')
        ->assertJsonPath('rows.0.load.over', false);
});

it('filters the Livewire rows by search and status after the live read', function () {
    $reporting = usageServer($this->team, $this->privateKey, 'reporting', ['is_metrics_enabled' => true]);
    rememberUsageReport($reporting);
    usageServer($this->team, $this->privateKey, 'offline', ['is_reachable' => false]);

    $component = Livewire::test(Usage::class)
        ->call('loadLive')
        ->call('toggleStatus', 'unreachable');
    expect($component->viewData('rows')->pluck('server.name')->all())->toBe(['offline'])
        ->and($component->viewData('statusCounts')->all())->toEqual(['needs_attention' => 1, 'unreachable' => 1]);

    $component->call('resetFilters')->set('search', 'REP');
    expect($component->viewData('rows')->pluck('server.name')->all())->toBe(['reporting'])
        ->and($component->viewData('rows')->first()['pending'])->toBeFalse();
});

it('refuses the page and the live read to a member limited to some projects', function () {
    $member = User::factory()->create();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->team->members()->attach($member->id, [
        'role' => 'member',
        'access' => json_encode([['scope' => 'project', 'uuid' => $project->uuid, 'levels' => ['read']]]),
    ]);
    $this->actingAs($member->fresh());
    session(['currentTeam' => $this->team]);

    $this->get('/dashboard/usage?ui=svelte')->assertForbidden();
    $this->getJson('/dashboard/usage/live')->assertForbidden();
});
