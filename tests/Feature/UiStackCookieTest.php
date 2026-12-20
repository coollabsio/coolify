<?php

use App\Livewire\Profile\Appearance;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Inertia\Testing\AssertableInertia;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('app.maintenance.store', 'array');
    config()->set('ui.stack', null);
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->updateOrCreate(['id' => 0], []));

    $this->user = User::factory()->create();
    $this->user->teams()->first()->update(['show_boarding' => false]);
});

it('opens a page in the new interface when the browser chose it in Appearance', function () {
    $this->actingAs($this->user)
        ->withCookie('coolify_ui_stack', 'svelte')
        ->get('/profile/appearance')
        ->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page->component('Profile/Appearance')->where('interface', 'svelte'));
});

it('opens a page in the classic interface', function (?string $cookie) {
    $request = $this->actingAs($this->user);
    if ($cookie !== null) {
        $request->withCookie('coolify_ui_stack', $cookie);
    }

    $request->get('/profile/appearance')
        ->assertOk()
        ->assertSeeLivewire(Appearance::class);
})->with([
    'classic chosen' => ['livewire'],
    'nothing chosen' => [null],
    'unknown value' => ['react'],
]);

it('opens the classic interface for one request with ui=livewire over the cookie', function () {
    $this->actingAs($this->user)
        ->withCookie('coolify_ui_stack', 'svelte')
        ->get('/profile/appearance?ui=livewire')
        ->assertOk()
        ->assertSeeLivewire(Appearance::class);
});

it('opens the login page in the new interface when the browser chose it', function () {
    $this->withCookie('coolify_ui_stack', 'svelte')
        ->get('/login')
        ->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page->component('Auth/Login'));
});

it('saves the chosen interface in a cookie for one year', function (string $interface) {
    $this->travelTo(now()->setDate(2026, 12, 20)->setTime(12, 0));

    $response = $this->actingAs($this->user)
        ->postJson('/profile/appearance/interface', ['interface' => $interface])
        ->assertOk()
        ->assertJson(['interface' => $interface, 'redirect' => '/profile/appearance'])
        ->assertCookie('coolify_ui_stack', $interface);

    $cookie = collect($response->headers->getCookies())->firstWhere(fn ($cookie) => $cookie->getName() === 'coolify_ui_stack');
    expect($cookie->getPath())->toBe('/')
        ->and($cookie->getSameSite())->toBe('lax')
        ->and($cookie->getExpiresTime())->toBe(now()->addYear()->getTimestamp());
})->with(['livewire', 'svelte']);

it('opens the next page in the interface that the browser saved', function () {
    $saved = $this->actingAs($this->user)
        ->postJson('/profile/appearance/interface', ['interface' => 'svelte'])
        ->assertOk();
    $cookie = collect($saved->headers->getCookies())->firstWhere(fn ($cookie) => $cookie->getName() === 'coolify_ui_stack');

    // The browser sends the cookie back as the server set it.
    $this->withUnencryptedCookie('coolify_ui_stack', $cookie->getValue())
        ->get('/profile/appearance')
        ->assertInertia(fn (AssertableInertia $page) => $page->component('Profile/Appearance'));
});

it('rejects an unknown interface', function (mixed $interface) {
    $this->actingAs($this->user)
        ->postJson('/profile/appearance/interface', ['interface' => $interface])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('interface')
        ->assertCookieMissing('coolify_ui_stack');
})->with([
    'unknown name' => ['react'],
    'other case' => ['Svelte'],
    'empty' => [''],
    'array' => [['svelte']],
]);

it('requires a login to save the interface', function () {
    $this->postJson('/profile/appearance/interface', ['interface' => 'svelte'])
        ->assertUnauthorized()
        ->assertCookieMissing('coolify_ui_stack');
});

it('loads a page of another team of the user in full without ui=svelte when the browser chose the new interface', function (?string $cookie, string $location) {
    $otherTeam = Team::factory()->create(['show_boarding' => false]);
    $otherTeam->members()->attach($this->user->id, ['role' => 'owner']);
    $project = Project::factory()->create(['team_id' => $otherTeam->id, 'uuid' => 'uistackproject00000000001']);

    $request = $this->actingAs($this->user)
        ->withSession(['currentTeam' => $this->user->teams()->where('teams.id', '!=', $otherTeam->id)->first()]);
    if ($cookie !== null) {
        $request->withCookie('coolify_ui_stack', $cookie);
    }

    $request->get("/project/{$project->uuid}", ['X-Inertia' => 'true', 'Purpose' => 'prefetch'])
        ->assertStatus(409)
        ->assertHeader('X-Inertia-Location', $location);
})->with([
    'new interface chosen' => ['svelte', 'http://localhost/project/uistackproject00000000001'],
    'nothing chosen' => [null, 'http://localhost/project/uistackproject00000000001?ui=svelte'],
]);
