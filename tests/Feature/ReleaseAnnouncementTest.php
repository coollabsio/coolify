<?php

use App\Http\Middleware\HandleInertiaRequests;
use App\Livewire\LayoutPopups;
use App\Livewire\SettingsDropdown;
use App\Models\InstanceSettings;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

/**
 * The release highlights of config/announcements.php: shown once after an upgrade in both page shells,
 * until the user dismisses them, and never to a user created on the installed version.
 */
beforeEach(function () {
    config()->set('app.maintenance.store', 'array');
    config()->set('ui.stack', null);
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->updateOrCreate(['id' => 0], []));

    // The user exists before the upgrade to 9.9.9.
    $this->user = User::factory()->create();
    $this->team = $this->user->teams()->first();
    $this->team->update(['show_boarding' => false]);
    config()->set('constants.coolify.version', '9.9.9');
    config()->set('announcements', ['9.9.9' => ['title' => 'Faster deploys', 'body' => 'Builds reuse layers.', 'items' => ['Smaller images.']]]);
});

function sveltePagePopups($test): mixed
{
    return $test->actingAs($test->user)->withSession(['currentTeam' => $test->team])
        ->withHeaders([
            'X-Inertia' => 'true',
            'X-Requested-With' => 'XMLHttpRequest',
            'X-Inertia-Version' => (string) app(HandleInertiaRequests::class)->version(request()),
        ])
        ->get('/profile?ui=svelte');

}

it('shows the release highlights in the Svelte shell until the user dismisses them', function () {
    sveltePagePopups($this)->assertOk()
        ->assertJsonPath('props.popups.announcement.title', 'Faster deploys')
        ->assertJsonPath('props.popups.announcement.items', ['Smaller images.'])
        ->assertJsonPath('props.popups.currentVersion', 'v9.9.9');

    $this->actingAs($this->user)->post('/shell/whats-new/announcement/dismiss')->assertNoContent();

    sveltePagePopups($this)->assertOk()->assertJsonPath('props.popups.announcement', null);
});

it('shows the release highlights in the Livewire shell until the user dismisses them', function () {
    $this->actingAs($this->user)->withSession(['currentTeam' => $this->team]);
    session(['currentTeam' => $this->team]);

    Livewire::test(LayoutPopups::class)->assertSee('Faster deploys');

    Livewire::test(SettingsDropdown::class, ['announcement' => ['identifier' => 'announcement:9.9.9', 'title' => 'Faster deploys']])
        ->call('dismissAnnouncement');

    Livewire::test(LayoutPopups::class)->assertDontSee('Faster deploys');
});

it('does not show the release highlights to a user created on the installed version', function () {
    $this->user = User::factory()->create();
    $this->team = $this->user->teams()->first();
    $this->team->update(['show_boarding' => false]);

    sveltePagePopups($this)->assertOk()->assertJsonPath('props.popups.announcement', null);
});
