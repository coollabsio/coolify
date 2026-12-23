<?php

use App\Models\InstanceSettings;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('app.maintenance.store', 'array');
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->updateOrCreate(['id' => 0], []));
});

it('keeps the Svelte UI on the redirect to the login page', function (string $uri, string $location) {
    $this->get($uri)->assertRedirect($location);
})->with([
    'from the Svelte UI' => ['/?ui=svelte', '/login?ui=svelte'],
    'from the Livewire UI' => ['/', '/login'],
    'with ui=livewire' => ['/?ui=livewire', '/login'],
]);

it('keeps the Svelte UI after a login from the Svelte login page', function () {
    $user = User::factory()->create(['email' => 'svelte@example.com']);
    $user->teams()->first()->update(['show_boarding' => false]);

    $this->post('/login?ui=svelte', ['email' => 'svelte@example.com', 'password' => 'password'])
        ->assertRedirect('/?ui=svelte');
});

it('keeps the Livewire UI after a login from the Livewire login page', function () {
    $user = User::factory()->create(['email' => 'livewire@example.com']);
    $user->teams()->first()->update(['show_boarding' => false]);

    $this->post('/login', ['email' => 'livewire@example.com', 'password' => 'password'])
        ->assertRedirect('/');
});

it('keeps the Svelte UI after a logout from the Svelte UI', function () {
    $this->actingAs(User::factory()->create())
        ->post('/logout?ui=svelte')
        ->assertRedirect('/?ui=svelte');
});

it('returns a failed Svelte login to the Svelte login page', function () {
    User::factory()->create(['email' => 'svelte@example.com']);

    $this->from('/login')
        ->post('/login?ui=svelte', ['email' => 'svelte@example.com', 'password' => 'wrong'])
        ->assertRedirect('/login?ui=svelte')
        ->assertSessionHasErrors('email');
});
