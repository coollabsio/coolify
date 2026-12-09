<?php

use App\Livewire\Profile\Index as ProfileIndex;
use App\Models\InstanceSettings;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Hash;
use Illuminate\Testing\TestResponse;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('app.maintenance.store', 'array');
    InstanceSettings::forceCreate(['id' => 0]);

    $this->user = User::factory()->create(['name' => 'Throttle User', 'password' => Hash::make('Summer2026!')]);
    $this->user->teams()->update(['show_boarding' => false]);
    $this->actingAs($this->user);
    session(['currentTeam' => $this->user->teams()->first()]);
});

function guessCurrentPasswordAtUpdate(string $guess): TestResponse
{
    return test()->putJson('/user/password', [
        'current_password' => $guess,
        'password' => 'x',
        'password_confirmation' => 'x',
    ]);
}

it('limits guesses of the current password at the password update', function () {
    foreach (range(1, 5) as $attempt) {
        guessCurrentPasswordAtUpdate("wrong-{$attempt}")
            ->assertStatus(422)
            ->assertJsonValidationErrors(['current_password', 'password']);
    }

    guessCurrentPasswordAtUpdate('Summer2026!')
        ->assertStatus(429)
        ->assertJsonValidationErrors('current_password');

    $this->putJson('/user/password', [
        'current_password' => 'Summer2026!',
        'password' => 'Other-Passw0rd!x',
        'password_confirmation' => 'Other-Passw0rd!x',
    ])->assertStatus(429);

    expect(Hash::check('Summer2026!', $this->user->fresh()->password))->toBeTrue();
});

it('limits guesses of the current password at the password confirmation', function () {
    foreach (range(1, 5) as $attempt) {
        $this->postJson('/user/confirm-password', ['password' => "wrong-{$attempt}"])->assertStatus(422);
    }

    $this->postJson('/user/confirm-password', ['password' => 'Summer2026!'])->assertStatus(429);

    expect(session('auth.password_confirmed_at'))->toBeNull();
});

it('limits guesses of the current password in the profile password form', function () {
    $component = Livewire::test(ProfileIndex::class);
    foreach (range(1, 5) as $attempt) {
        $component->set('current_password', "wrong-{$attempt}")
            ->set('new_password', 'Other-Passw0rd!x')
            ->set('new_password_confirmation', 'Other-Passw0rd!x')
            ->call('resetPassword');
    }

    $component->set('current_password', 'Summer2026!')
        ->set('new_password', 'Other-Passw0rd!x')
        ->set('new_password_confirmation', 'Other-Passw0rd!x')
        ->call('resetPassword');

    expect(Hash::check('Summer2026!', $this->user->fresh()->password))->toBeTrue();
});

it('accepts the right current password after wrong guesses below the limit', function () {
    foreach (range(1, 4) as $attempt) {
        guessCurrentPasswordAtUpdate("wrong-{$attempt}")->assertStatus(422);
    }

    $this->postJson('/user/confirm-password', ['password' => 'Summer2026!'])->assertSuccessful();
    expect(session('auth.password_confirmed_at'))->not->toBeNull();
});
