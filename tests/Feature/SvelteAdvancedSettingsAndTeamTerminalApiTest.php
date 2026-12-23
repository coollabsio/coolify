<?php

use App\Http\Middleware\HandleInertiaRequests;
use App\Http\Middleware\PreventRequestsDuringMaintenance;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Once;

uses(RefreshDatabase::class);

/*
 * The Svelte (Inertia) versions of Settings > Advanced (trusted proxies, Terminal API, upload storage, default theme)
 * and of the Terminal API switch of Team > General.
 */

beforeEach(function () {
    $this->withoutMiddleware(PreventRequestsDuringMaintenance::class);
    config()->set('constants.coolify.self_hosted', true);
    $this->settings = InstanceSettings::forceCreate(['id' => 0]);
    $this->rootTeam = Team::factory()->create(['id' => 0, 'show_boarding' => false]);
    Server::factory()->create(['id' => 0, 'team_id' => 0]);
    Once::flush();
});

function svelteAdvancedHeaders(): array
{
    return [
        'X-Inertia' => 'true',
        'X-Inertia-Version' => (string) app(HandleInertiaRequests::class)->version(request()),
    ];
}

function actingAsSvelteInstanceAdmin(): User
{
    $user = User::factory()->create();
    test()->rootTeam->members()->attach($user->id, ['role' => 'admin']);
    test()->actingAs($user);
    session(['currentTeam' => test()->rootTeam]);

    return $user;
}

/** The form of the Svelte Advanced page, as the browser has it after the page load. */
function svelteAdvancedForm(): array
{
    return test()->withHeaders(svelteAdvancedHeaders())->get('/settings/advanced?ui=svelte')->assertOk()->json('props.form');
}

test('svelte advanced settings save the trusted proxies and the terminal api from a listbox save', function () {
    actingAsSvelteInstanceAdmin();
    $form = svelteAdvancedForm();
    expect($form['is_terminal_api_enabled'])->toBeFalse()
        ->and($form['upload_storage'])->toBe('local');

    $this->withHeaders(svelteAdvancedHeaders())
        ->post('/settings/advanced/instant-save', [
            ...$form,
            'trusted_proxies' => ' Coolify-Proxy , 172.18.0.1,fd00::/64 ',
            'is_terminal_api_enabled' => true,
        ])
        ->assertOk()
        ->assertJsonPath('props.form.trusted_proxies', 'coolify-proxy,172.18.0.1,fd00::/64')
        ->assertJsonPath('props.form.is_terminal_api_enabled', true);

    $settings = $this->settings->fresh();
    expect($settings->trusted_proxies)->toBe('coolify-proxy,172.18.0.1,fd00::/64')
        ->and($settings->is_terminal_api_enabled)->toBeTrue();
});

test('svelte advanced settings have no navigation setting and a save keeps its stored value', function (string $url, bool $stored) {
    actingAsSvelteInstanceAdmin();
    $this->settings->update(['is_wire_navigate_enabled' => $stored, 'do_not_track' => false]);
    Once::flush();
    $form = svelteAdvancedForm();
    expect($form)->not->toHaveKey('is_wire_navigate_enabled');

    // A page that was loaded before the upgrade can still send the field.
    $this->withHeaders(svelteAdvancedHeaders())
        ->post($url, [...$form, 'do_not_track' => true, 'is_wire_navigate_enabled' => ! $stored])
        ->assertOk()
        ->assertJsonPath('flash.toast.type', 'success');
    $this->withHeaders(svelteAdvancedHeaders())
        ->post($url, [...$form, 'do_not_track' => true])
        ->assertOk()
        ->assertJsonPath('flash.toast.type', 'success');

    $settings = $this->settings->fresh();
    expect($settings->is_wire_navigate_enabled)->toBe($stored)
        ->and($settings->do_not_track)->toBeTrue();
})->with(['/settings/advanced', '/settings/advanced/instant-save'])->with([true, false]);

test('svelte advanced settings refuse invalid trusted proxies', function (string $url) {
    actingAsSvelteInstanceAdmin();
    $this->settings->update(['trusted_proxies' => 'coolify-proxy']);

    $this->withHeaders(svelteAdvancedHeaders())
        ->post($url, [...svelteAdvancedForm(), 'trusted_proxies' => '0.0.0.0/0', 'is_terminal_api_enabled' => true])
        ->assertOk()
        ->assertJsonPath('flash.toast.type', 'error');

    $settings = $this->settings->fresh();
    expect($settings->trusted_proxies)->toBe('coolify-proxy')
        ->and($settings->is_terminal_api_enabled)->toBeFalse();
})->with(['/settings/advanced', '/settings/advanced/instant-save']);

test('svelte advanced settings refuse an upload storage that is not an s3 storage of the root team', function () {
    actingAsSvelteInstanceAdmin();

    $this->withHeaders(svelteAdvancedHeaders())
        ->post('/settings/advanced/instant-save', [...svelteAdvancedForm(), 'upload_storage' => 's3:999'])
        ->assertOk()
        ->assertJsonPath('flash.toast.type', 'error')
        ->assertJsonPath('props.form.upload_storage', 'local');

    expect($this->settings->fresh()->upload_s3_storage_id)->toBeNull();
});

test('svelte default theme saves the normalized code and removes it with null', function () {
    actingAsSvelteInstanceAdmin();

    $this->postJson('/settings/advanced/custom-theme', ['code' => ' #ABC, 112233 #445566,#778899 '])
        ->assertOk()
        ->assertJsonPath('customTheme', '#aabbcc,#112233,#445566,#778899');
    expect($this->settings->fresh()->custom_theme)->toBe('#aabbcc,#112233,#445566,#778899');

    $this->postJson('/settings/advanced/custom-theme', ['code' => null])
        ->assertOk()
        ->assertJsonPath('customTheme', null);
    expect($this->settings->fresh()->custom_theme)->toBeNull();
});

test('svelte default theme rejects anything but four hex colors', function (mixed $code) {
    actingAsSvelteInstanceAdmin();

    $this->postJson('/settings/advanced/custom-theme', ['code' => $code])
        ->assertStatus(422)
        ->assertJsonStructure(['errors' => ['custom_theme']]);

    expect($this->settings->fresh()->custom_theme)->toBeNull();
})->with([
    'three colors' => ['#111111,#222222,#333333'],
    'not hex' => ['red,green,blue,black'],
    'not a string' => [['#111111']],
]);

test('svelte default theme is refused for an admin of another team', function () {
    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user->id, ['role' => 'owner']);
    $this->actingAs($user);
    session(['currentTeam' => $team]);

    $this->postJson('/settings/advanced/custom-theme', ['code' => '#111111,#222222,#333333,#444444'])->assertForbidden();

    expect($this->settings->fresh()->custom_theme)->toBeNull();
});

/** The settings of the Svelte team page, as the browser has them after the page load. */
function svelteTeamSettings(): array
{
    $team = test()->withHeaders(svelteAdvancedHeaders())->get('/team?ui=svelte')->assertOk()->json('props.team');

    return collect($team)->only(['name', 'description', 'is_mcp_server_enabled', 'is_build_server_fallback_enabled', 'is_two_factor_required', 'is_terminal_api_enabled'])->all();
}

describe('team terminal api', function () {
    beforeEach(function () {
        $this->team = Team::factory()->create(['show_boarding' => false, 'is_terminal_api_enabled' => true]);
        $this->admin = User::factory()->create();
        $this->team->members()->attach($this->admin->id, ['role' => 'admin']);
        $this->actingAs($this->admin);
        session(['currentTeam' => $this->team]);
    });

    test('svelte team settings change the terminal api', function () {
        $settings = svelteTeamSettings();
        $loaded = collect($settings)->except(['name', 'description'])->all();

        $this->withHeaders(svelteAdvancedHeaders())
            ->post('/team', ['teamId' => $this->team->id, ...$settings, 'is_terminal_api_enabled' => false, 'loadedToggles' => $loaded])
            ->assertOk()
            ->assertJsonPath('props.team.is_terminal_api_enabled', false);

        expect($this->team->fresh()->is_terminal_api_enabled)->toBeFalse();
    });

    test('a stale svelte team page does not re-enable the terminal api', function () {
        $settings = svelteTeamSettings();
        $loaded = collect($settings)->except(['name', 'description'])->all();

        // Another administrator disables the Terminal API after the page loaded.
        $this->team->fresh()->update(['is_terminal_api_enabled' => false]);

        $this->withHeaders(svelteAdvancedHeaders())
            ->post('/team', ['teamId' => $this->team->id, ...$settings, 'name' => 'Renamed Team', 'loadedToggles' => $loaded])
            ->assertOk();

        $team = $this->team->fresh();
        expect($team->name)->toBe('Renamed Team')
            ->and($team->is_terminal_api_enabled)->toBeFalse();
    });
});
