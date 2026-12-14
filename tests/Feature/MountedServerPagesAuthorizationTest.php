<?php

use App\Livewire\Dashboard;
use App\Livewire\Dashboard\ServerMetricsChart;
use App\Livewire\Server\Charts;
use App\Livewire\Server\CloudflareTunnel;
use App\Livewire\Server\GithubRunnerExecutions;
use App\Livewire\Server\Navbar;
use App\Livewire\Server\Resources;
use App\Livewire\Server\Show;
use App\Livewire\Tags\Show as TagShow;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Livewire\Features\SupportTesting\Testable;
use Livewire\Livewire;

uses(RefreshDatabase::class);

/*
 * A page that is already open keeps sending requests (polls, broadcast listeners, buttons). Livewire
 * restores the server of such a request from the snapshot, so every request must check the user again.
 */
beforeEach(function () {
    Queue::fake();
    Server::flushIdentityMap();
    InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(['id' => 0], []));

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner->id, ['role' => 'owner']);
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'member']);

    $privateKey = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $this->server = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => $privateKey->id, 'name' => 'first-name']);
    $this->server->settings->update(['is_reachable' => true, 'is_usable' => true, 'is_metrics_enabled' => true]);
    $this->server = $this->server->fresh();

    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);

    $sample = json_encode([['time' => (string) now()->getTimestampMs(), 'percent' => '42.5', 'usedPercent' => '77.7']]);
    fakeRemoteProcesses([
        '*coolify-sentinel*' => Process::result(output: implode("\x1e", array_fill(0, 5, $sample))),
        '*' => Process::result(output: ''),
    ]);
});

afterEach(function () {
    Server::flushIdentityMap();
});

dataset('mounted server components', [
    'metrics page' => [fn () => [Livewire::test(Charts::class, ['server_uuid' => $this->server->uuid]), 'pollData']],
    'resources page' => [fn () => [Livewire::withQueryParams(['server_uuid' => $this->server->uuid])->test(Resources::class), 'refreshStatus']],
    'general page' => [fn () => [Livewire::test(Show::class, ['server_uuid' => $this->server->uuid]), 'refresh']],
    'validation listener' => [fn () => [Livewire::test(Show::class, ['server_uuid' => $this->server->uuid]), 'handleServerValidated']],
    'cloudflare tunnel page' => [fn () => [Livewire::test(CloudflareTunnel::class, ['server_uuid' => $this->server->uuid]), 'refresh']],
    'navbar' => [fn () => [Livewire::test(Navbar::class, ['server' => $this->server]), 'refreshServer']],
    'runner list' => [fn () => [Livewire::test(GithubRunnerExecutions::class, ['server' => $this->server]), '$refresh']],
    'dashboard chart' => [fn () => [Livewire::test(ServerMetricsChart::class, ['server' => $this->server]), 'loadData']],
]);

it('refuses mounted server components for a user removed from the server team', function (Closure $build) {
    /** @var Testable $component */
    [$component, $method] = $build->call($this);
    Process::fake();

    $this->team->members()->detach($this->user->id);
    $this->actingAs($this->user->fresh());

    $component->call($method)->assertForbidden();

    Process::assertNothingRan();
})->with('mounted server components');

it('keeps mounted server components working after the member switches to another team', function (Closure $build) {
    /** @var Testable $component */
    [$component, $method] = $build->call($this);

    session(['currentTeam' => $this->user->teams()->where('personal_team', true)->firstOrFail()]);

    $component->call($method)->assertOk();
})->with('mounted server components');

it('does not send metrics of the server to a removed member', function () {
    $component = Livewire::test(Charts::class, ['server_uuid' => $this->server->uuid])
        ->call('loadData')
        ->assertDispatched('refreshChartData-server-metrics');

    $this->team->members()->detach($this->user->id);
    $this->actingAs($this->user->fresh());

    $component->call('loadData')
        ->assertForbidden()
        ->assertNotDispatched('refreshChartData-server-metrics');
});

it('does not list resources added to the server after the member was removed', function () {
    $component = Livewire::withQueryParams(['server_uuid' => $this->server->uuid])->test(Resources::class);

    $this->team->members()->detach($this->user->id);
    $this->actingAs($this->user->fresh());

    Application::factory()->create([
        'name' => 'billing-api',
        'environment_id' => Environment::factory()->create([
            'project_id' => Project::factory()->create(['team_id' => $this->team->id])->id,
        ])->id,
        'destination_id' => StandaloneDocker::query()->where('server_id', $this->server->id)->firstOrFail()->id,
        'destination_type' => StandaloneDocker::class,
    ]);

    // Sorting only renders the page again, and the render reads the resources of the server.
    $component->call('setSort', 'name_desc')
        ->assertForbidden()
        ->assertDontSee('billing-api');
});

it('does not render the dashboard of a team again for a removed member', function (string $record) {
    if ($record === 'project') {
        $this->server->delete();
    }
    Project::factory()->create(['team_id' => $this->team->id, 'name' => 'first-project']);
    $component = Livewire::test(Dashboard::class)->assertSee('first-project');

    $this->team->members()->detach($this->user->id);
    $this->actingAs($this->user->fresh());
    session(['currentTeam' => $this->user->teams()->where('personal_team', true)->firstOrFail()]);

    $component->call('setProjectSort', 'name-desc')->assertForbidden();
})->with(['server', 'project']);

it('keeps the dashboard of a team working after the member switches to another team', function () {
    Project::factory()->create(['team_id' => $this->team->id, 'name' => 'first-project']);
    $component = Livewire::test(Dashboard::class)->assertSee('first-project');

    session(['currentTeam' => $this->user->teams()->where('personal_team', true)->firstOrFail()]);

    $component->call('setProjectSort', 'name-desc')->assertOk();
});

it('does not list the resources of a team on a mounted tag page for a removed member', function () {
    Tag::create(['name' => 'hello', 'team_id' => $this->team->id]);
    $component = Livewire::test(TagShow::class, ['tagName' => 'hello']);

    $this->team->members()->detach($this->user->id);
    $this->actingAs($this->user->fresh());

    $component->call('openConnectResources')->assertForbidden();
});

it('keeps a mounted tag page working after the member switches to another team', function () {
    Tag::create(['name' => 'hello', 'team_id' => $this->team->id]);
    $component = Livewire::test(TagShow::class, ['tagName' => 'hello']);

    session(['currentTeam' => $this->user->teams()->where('personal_team', true)->firstOrFail()]);

    $component->call('openConnectResources')->assertOk()->assertSet('connectResourcesOpen', true);
});
