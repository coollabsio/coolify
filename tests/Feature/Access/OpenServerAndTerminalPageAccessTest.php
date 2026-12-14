<?php

use App\Livewire\Terminal\Index as TerminalIndex;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Testing\TestResponse;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    config(['cache.default' => 'array', 'app.maintenance.store' => 'array']);
    InstanceSettings::forceCreate(['id' => 0]);
    Server::flushIdentityMap();
    Cache::flush();

    $this->team = Team::factory()->create(['show_boarding' => false]);
    $key = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $this->server = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => $key->id]);
    $this->server->settings()->update(['is_reachable' => true, 'is_usable' => true, 'is_terminal_enabled' => true]);
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);

    $this->user = User::factory()->create();
    $this->ownTeam = $this->user->teams()->where('personal_team', true)->firstOrFail();
    $this->ownTeam->update(['show_boarding' => false]);
});

function openPageUser(object $test, string $role): void
{
    $test->team->members()->attach($test->user->id, ['role' => $role]);
    $test->actingAs($test->user)->withSession(['currentTeam' => $test->team->fresh()]);
}

/**
 * Send one Livewire update of the component as the browser does, with the snapshot that the page rendered.
 */
function openPageRefresh(object $test, string $page, string $component): TestResponse
{
    preg_match_all('/wire:snapshot="([^"]+)"/', $page, $attributes);
    $snapshot = collect($attributes[1])
        ->map(fn (string $attribute) => html_entity_decode($attribute, ENT_QUOTES))
        ->firstOrFail(fn (string $snapshot) => data_get(json_decode($snapshot, true), 'memo.name') === $component);

    return $test->json('POST', '/livewire/update', ['components' => [[
        'snapshot' => $snapshot,
        'updates' => (object) [],
        'calls' => [],
    ]]], ['X-Livewire' => 'true', 'Accept' => '*/*']);
}

function openPageSwitchToOwnTeam(object $test): void
{
    $test->withSession(['currentTeam' => $test->ownTeam->fresh()]);
}

test('a member limited to some projects cannot use an open server page after switching to another team', function () {
    openPageUser($this, 'member');
    $page = $this->get(route('server.show', ['server_uuid' => $this->server->uuid]))->assertOk()->getContent();

    $this->team->members()->updateExistingPivot($this->user->id, [
        'access' => json_encode([['scope' => 'project', 'uuid' => $this->project->uuid, 'levels' => ['read', 'write']]]),
    ]);
    // The next request reads the membership again.
    $this->user->refresh();
    openPageSwitchToOwnTeam($this);

    openPageRefresh($this, $page, 'server.show')->assertForbidden();
});

test('a team-wide member and an admin keep using an open server page after switching to another team', function (string $role) {
    openPageUser($this, $role);
    $page = $this->get(route('server.show', ['server_uuid' => $this->server->uuid]))->assertOk()->getContent();

    openPageSwitchToOwnTeam($this);

    openPageRefresh($this, $page, 'server.show')->assertOk();
})->with(['member', 'admin']);

test('an admin demoted to member cannot use an open terminal page', function (bool $switchesTeam) {
    openPageUser($this, 'admin');
    session(['currentTeam' => $this->team->fresh()]);
    $terminal = Livewire::test(TerminalIndex::class);
    expect(collect($terminal->get('servers'))->pluck('uuid')->all())->toBe([$this->server->uuid]);

    $this->team->members()->updateExistingPivot($this->user->id, ['role' => 'member']);
    $this->user->refresh();
    if ($switchesTeam) {
        session(['currentTeam' => $this->ownTeam->fresh()]);
    }

    $terminal->call('$refresh')->assertForbidden();
})->with(['same session team' => false, 'session switched to an own team' => true]);

test('an admin keeps using an open terminal page', function () {
    openPageUser($this, 'admin');
    session(['currentTeam' => $this->team->fresh()]);

    $terminal = Livewire::test(TerminalIndex::class)->call('$refresh')->assertOk();

    expect(collect($terminal->get('servers'))->pluck('uuid')->all())->toBe([$this->server->uuid]);
});
