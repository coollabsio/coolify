<?php

use App\Models\InstanceSettings;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Password;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('app.maintenance.store', 'array');

    InstanceSettings::query()->forceCreate(['id' => 0]);
    User::factory()->create(['email' => 'known@example.com']);
});

function resetPasswordEnumerationPayload(string $email, string $token): array
{
    return [
        'email' => $email,
        'token' => $token,
        'password' => 'New-Password-123!',
        'password_confirmation' => 'New-Password-123!',
    ];
}

it('answers a wrong reset token the same for known and unknown addresses', function () {
    $known = $this->postJson('/reset-password', resetPasswordEnumerationPayload('known@example.com', 'not-a-token'));
    $unknown = $this->postJson('/reset-password', resetPasswordEnumerationPayload('unknown@example.com', 'not-a-token'));

    $known->assertUnprocessable()->assertJsonValidationErrors(['email' => __('passwords.token')]);
    expect($unknown->status())->toBe($known->status())
        ->and($unknown->json())->toBe($known->json());
});

it('answers a wrong reset token the same for known and unknown addresses on the reset form', function () {
    $this->post('/reset-password', resetPasswordEnumerationPayload('known@example.com', 'not-a-token'))
        ->assertSessionHasErrors(['email' => __('passwords.token')]);
    $this->post('/reset-password', resetPasswordEnumerationPayload('unknown@example.com', 'not-a-token'))
        ->assertSessionHasErrors(['email' => __('passwords.token')]);
});

it('resets the password with a valid token', function () {
    $user = User::query()->where('email', 'known@example.com')->firstOrFail();
    $token = Password::broker(config('fortify.passwords'))->createToken($user);

    $this->post('/reset-password', resetPasswordEnumerationPayload('known@example.com', $token))
        ->assertSessionHasNoErrors();

    expect(Hash::check('New-Password-123!', $user->fresh()->password))->toBeTrue();
});
