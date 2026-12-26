<?php

use App\Livewire\Dashboard;
use App\Livewire\Team\InviteLink;
use App\Models\AuditEvent;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\TeamInvitation;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Mail;
use Illuminate\Support\Facades\Password;
use Illuminate\Support\Once;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0, 'fqdn' => null]);
    Once::flush();
    Mail::fake();
    $this->withoutVite();
    config()->set('app.maintenance.store', 'array');

    $this->team = Team::factory()->create(['name' => 'Acme Platform']);
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner, ['role' => 'owner']);
});

/**
 * Invites the address as admin through the invite form, without the email settings of the instance.
 */
function inviteAsAdmin(string $email): TeamInvitation
{
    test()->actingAs(test()->owner);
    session(['currentTeam' => test()->team]);
    Livewire::test(InviteLink::class)
        ->set('email', $email)
        ->set('role', 'admin')
        ->call('viaLink')
        ->assertDispatched('success');
    auth()->logout();
    session()->flush();

    return TeamInvitation::whereEmail($email)->sole();
}

function signInInvitee(User $user): void
{
    Team::query()->update(['show_boarding' => false]);
    test()->actingAs($user);
    session(['currentTeam' => $user->teams()->where('personal_team', true)->sole()]);
}

/**
 * The form fields that the invitation page posts when the user opens the link.
 *
 * @return array<string, string>
 */
function invitationFormFields(string $link): array
{
    $html = test()->get($link)->assertOk()->assertSee('Acme Platform')->getContent();
    preg_match('/name="token" value="([^"]*)"/', $html, $matches);

    return isset($matches[1]) ? ['token' => $matches[1]] : [];
}

test('unverified user cannot open or accept an invitation without its link', function (string $verb, array $input) {
    $user = User::factory()->unverified()->create(['email' => 'invitee@example.com']);
    $invitation = inviteAsAdmin($user->email);
    signInInvitee($user);

    $url = "/invitations/{$invitation->uuid}";
    $response = $verb === 'get' ? $this->get($url.'?'.http_build_query($input)) : $this->post($url, $input);

    $response->assertStatus(400)->assertDontSee('Acme Platform');
    expect($user->teams()->whereKey($this->team->id)->exists())->toBeFalse();
    $this->assertDatabaseHas('team_invitations', ['id' => $invitation->id]);
})->with(['get', 'post'])->with([
    'no token' => [[]],
    'empty token' => [['token' => '']],
    'wrong token' => [['token' => 'wrong-token']],
    'array token' => [['token' => ['wrong-token']]],
]);

test('unverified user cannot accept an invitation whose link has no token', function (array $input) {
    $user = User::factory()->unverified()->create(['email' => 'invitee@example.com']);
    TeamInvitation::create([
        'team_id' => $this->team->id,
        'uuid' => 'older-invitation',
        'email' => $user->email,
        'role' => 'admin',
        'link' => url('/invitations/older-invitation'),
        'via' => 'link',
    ]);
    signInInvitee($user);

    $this->post('/invitations/older-invitation', $input)->assertStatus(400);

    expect($user->teams()->whereKey($this->team->id)->exists())->toBeFalse();
})->with(['no token' => [[]], 'empty token' => [['token' => '']]]);

test('unverified user accepts an invitation with its link on an instance without email', function () {
    $user = User::factory()->unverified()->create(['email' => 'invitee@example.com']);
    $invitation = inviteAsAdmin($user->email);
    signInInvitee($user);

    $this->post("/invitations/{$invitation->uuid}", invitationFormFields($invitation->link))
        ->assertRedirect(route('team.index'));

    expect($user->teams()->whereKey($this->team->id)->first()?->pivot->role)->toBe('admin')
        ->and($user->refresh()->hasVerifiedEmail())->toBeFalse();
    $this->assertDatabaseMissing('team_invitations', ['id' => $invitation->id]);
});

test('verified user accepts an invitation without its link', function () {
    $user = User::factory()->create(['email' => 'invitee@example.com']);
    $invitation = inviteAsAdmin($user->email);
    signInInvitee($user);

    $this->post("/invitations/{$invitation->uuid}")->assertRedirect(route('team.index'));

    expect($user->teams()->whereKey($this->team->id)->first()?->pivot->role)->toBe('admin');
});

test('user cannot accept an invitation for another address with its link', function (bool $verified) {
    User::factory()->unverified()->create(['email' => 'invitee@example.com']);
    $invitation = inviteAsAdmin('invitee@example.com');
    $other = User::factory()->create(['email' => 'other@example.com', 'email_verified_at' => $verified ? now() : null]);
    signInInvitee($other);
    parse_str((string) parse_url($invitation->link, PHP_URL_QUERY), $query);

    $this->get($invitation->link)->assertStatus(400);
    $this->post("/invitations/{$invitation->uuid}", $query)->assertStatus(400);

    expect($other->teams()->whereKey($this->team->id)->exists())->toBeFalse();
    $this->assertDatabaseHas('team_invitations', ['id' => $invitation->id]);
})->with(['verified' => true, 'unverified' => false]);

test('dashboard lists the invitations of an address only after its verification', function () {
    $user = User::factory()->unverified()->create(['email' => 'invitee@example.com']);
    $invitation = inviteAsAdmin($user->email);
    signInInvitee($user);

    Livewire::test(Dashboard::class)
        ->assertDontSee('Acme Platform')
        ->assertDontSee($invitation->uuid);

    $user->markEmailAsVerified();

    Livewire::test(Dashboard::class)
        ->assertSee('Acme Platform')
        ->assertSee($invitation->uuid);
});

test('password reset records the email verification of an invitation account once', function (bool $verified, int $auditRows) {
    $user = User::factory()->create([
        'email' => 'invitee@example.com',
        'email_verified_at' => $verified ? now() : null,
        'created_by_invitation' => true,
    ]);

    $this->post('/reset-password', [
        'token' => Password::broker(config('fortify.passwords'))->createToken($user),
        'email' => $user->email,
        'password' => 'Owner-Password-123!',
        'password_confirmation' => 'Owner-Password-123!',
    ])->assertSessionHasNoErrors()->assertRedirect(route('login'));

    expect($user->refresh()->hasVerifiedEmail())->toBeTrue()
        ->and(AuditEvent::query()->where('event', 'auth.user.email_verified')->where('actor_id', $user->id)->count())->toBe($auditRows);
})->with([
    'unverified address' => [false, 1],
    'verified address' => [true, 0],
]);
