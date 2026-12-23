<?php

use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Inertia\Testing\AssertableInertia;

/*
 * The starred pages and the attention marks of the Svelte resource and server menus
 * (components/starred-menu, x-attention-mark of the Blade sidebars).
 */

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(['id' => 0], ['id' => 0]));
    config()->set('app.maintenance.store', 'array');
    config()->set('ui.stack', 'svelte');
    Server::flushIdentityMap();

    $this->team = Team::factory()->create(['show_boarding' => false]);
    $this->user = User::factory()->create();
    $this->user->teams()->attach($this->team, ['role' => 'owner']);

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $destination = $this->server->standaloneDockers()->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = $project->environments()->firstOrFail();
    $this->makeApplication = fn (string $buildPack): Application => Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => $buildPack,
        'fqdn' => null,
    ])->fresh();
    $this->applicationPath = fn (Application $application): string => "/project/{$project->uuid}/environment/{$environment->uuid}/application/{$application->uuid}";

    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
});

/** The item of a Svelte menu (layout.menu or serverLayout.menu) with the given label. */
function svelteStarredMenuItem(array $menu, string $label): ?array
{
    return collect($menu)->flatMap(fn (array $group): array => $group['items'])->firstWhere('label', $label);
}

it('marks the General item of an application that has an open recommendation', function () {
    $application = ($this->makeApplication)('nixpacks');

    $this->get(($this->applicationPath)($application))->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->component('Resource/Configuration')
        ->where('layout.menu', fn ($menu) => svelteStarredMenuItem($menu->toArray(), 'General')['attention'] === '1 recommendation'));
});

it('shows no mark on the General item of an application without recommendations', function () {
    $application = ($this->makeApplication)('dockerfile');

    $this->get(($this->applicationPath)($application))->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->where('layout.menu', fn ($menu) => svelteStarredMenuItem($menu->toArray(), 'General')['attention'] === null));
});

it('gives each server menu item its route name and marks a pending host key change', function () {
    $this->server->settings()->update(['ssh_host_key_pending' => 'ssh-ed25519 AAAA']);

    $this->get("/server/{$this->server->uuid}")->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->component('Server/Show')
        ->where('serverLayout.menu', function ($menu) {
            $menu = $menu->toArray();

            return svelteStarredMenuItem($menu, 'Security')['warning'] === 'SSH host key change pending'
                && svelteStarredMenuItem($menu, 'Security')['route'] === 'server.security'
                && svelteStarredMenuItem($menu, 'General')['route'] === 'server.show'
                && svelteStarredMenuItem($menu, 'General')['warning'] === null;
        }));
});

it('gives the saved stars to a Svelte page', function () {
    $this->putJson(route('profile.starred-menu-items'), ['menu' => 'server', 'items' => ['server.destinations', 'server.show']])
        ->assertNoContent();

    // The next request loads the user again, as a real request does.
    $html = $this->actingAs($this->user->fresh())->get("/server/{$this->server->uuid}")->assertOk()->getContent();

    preg_match('#<script type="application/json" id="starred-menu-items">(.*?)</script>#s', $html, $match);
    expect(json_decode($match[1] ?? 'null', true))->toBe(['server' => ['server.destinations', 'server.show']]);
});
