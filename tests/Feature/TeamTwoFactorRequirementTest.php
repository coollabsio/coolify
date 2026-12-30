<?php

use App\Http\Middleware\RequireTeamTwoFactor;
use App\Livewire\SwitchTeam;
use App\Livewire\Team\Index;
use App\Livewire\Team\Member;
use App\Models\CloudProviderToken;
use App\Models\InstanceSettings;
use App\Models\OauthIdentity;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\Request;
use Illuminate\Testing\TestResponse;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    $this->team = Team::factory()->create(['show_boarding' => false]);
});

function twoFactorTeamUser(Team $team, string $role = 'member', bool $twoFactorEnabled = false): User
{
    $user = User::factory()->create([
        'name' => fake()->name(),
        'two_factor_confirmed_at' => $twoFactorEnabled ? now() : null,
    ]);
    $team->members()->attach($user->id, ['role' => $role]);

    return $user;
}

/**
 * The personal team of the user, which does not require 2FA.
 */
function twoFactorPersonalTeam(User $user): Team
{
    $personalTeam = $user->teams()->where('personal_team', true)->firstOrFail();
    $personalTeam->update(['show_boarding' => false]);

    return $personalTeam->fresh();
}

/**
 * Send one Livewire update as the browser does. Each call is [component name, method, changed properties,
 * method parameters], and its snapshot is the one that the server rendered into the page.
 */
function twoFactorLivewireUpdate(object $test, string $page, array $calls): TestResponse
{
    preg_match_all('/wire:snapshot="([^"]+)"/', $page, $attributes);
    $snapshots = collect($attributes[1])->map(fn (string $attribute) => html_entity_decode($attribute, ENT_QUOTES));

    $components = collect($calls)->map(fn (array $call) => [
        'snapshot' => $snapshots->firstOrFail(fn (string $snapshot) => data_get(json_decode($snapshot, true), 'memo.name') === $call[0]),
        'updates' => (object) ($call[2] ?? []),
        'calls' => [['path' => '', 'method' => $call[1], 'params' => $call[3] ?? []]],
    ])->all();

    // Livewire sends JSON but does not ask for a JSON response.
    return $test->json('POST', '/livewire/update', ['components' => $components], ['X-Livewire' => 'true', 'Accept' => '*/*']);
}

test('a member without 2fa is sent to the setup page when the team requires 2fa', function () {
    $user = twoFactorTeamUser($this->team);
    // The session holds the team from before the change.
    $teamBeforeChange = $this->team->fresh();
    $this->team->update(['is_two_factor_required' => true]);
    $this->actingAs($user)->withSession(['currentTeam' => $teamBeforeChange]);

    $this->get('/profile')->assertRedirect(route('two-factor.required'));
    $this->getJson('/profile')->assertForbidden();
});

test('a member without 2fa can open the 2fa setup pages', function () {
    $user = twoFactorTeamUser($this->team);
    $this->team->update(['is_two_factor_required' => true]);
    $this->actingAs($user)->withSession(['currentTeam' => $this->team]);

    $this->get('/two-factor-required')->assertOk()->assertSee('Configure 2FA');
    $this->get('/user/confirm-password')->assertOk();
});

test('a member with 2fa can use a team that requires 2fa', function () {
    $user = twoFactorTeamUser($this->team, twoFactorEnabled: true);
    $this->team->update(['is_two_factor_required' => true]);
    $this->actingAs($user)->withSession(['currentTeam' => $this->team]);

    $this->get('/profile')->assertOk();
    $this->get('/two-factor-required')->assertRedirect(route('dashboard'));
});

test('a member without 2fa can use a team that does not require 2fa', function () {
    $user = twoFactorTeamUser($this->team);
    $this->actingAs($user)->withSession(['currentTeam' => $this->team]);

    $this->get('/profile')->assertOk();
});

test('an admin with 2fa can require 2fa for the team', function () {
    $admin = twoFactorTeamUser($this->team, 'admin', twoFactorEnabled: true);
    $this->actingAs($admin);
    session(['currentTeam' => $this->team]);

    Livewire::test(Index::class)
        ->set('is_two_factor_required', true)
        ->call('submit')
        ->assertDispatched('success');

    expect($this->team->fresh()->is_two_factor_required)->toBeTrue();
});

test('an admin without 2fa cannot require 2fa for the team', function () {
    $admin = twoFactorTeamUser($this->team, 'admin');
    $this->actingAs($admin);
    session(['currentTeam' => $this->team]);

    Livewire::test(Index::class)
        ->set('is_two_factor_required', true)
        ->call('submit')
        ->assertDispatched('error');

    expect($this->team->fresh()->is_two_factor_required)->toBeFalse();
});

test('a member cannot require 2fa for the team', function () {
    $member = twoFactorTeamUser($this->team, twoFactorEnabled: true);
    $this->actingAs($member);
    session(['currentTeam' => $this->team]);

    Livewire::test(Index::class)
        ->set('is_two_factor_required', true)
        ->call('submit');

    expect($this->team->fresh()->is_two_factor_required)->toBeFalse();
});

test('the setup page shows the error for a wrong 2fa code', function () {
    $user = twoFactorTeamUser($this->team);
    $user->forceFill(['two_factor_secret' => encrypt('JBSWY3DPEHPK3PXP')])->save();
    $this->team->update(['is_two_factor_required' => true]);
    $this->actingAs($user)->withSession(['currentTeam' => $this->team, 'auth.password_confirmed_at' => time()]);

    $this->from('/two-factor-required')
        ->post('/user/confirmed-two-factor-authentication', ['code' => '000000'])
        ->assertRedirect('/two-factor-required');

    $this->get('/two-factor-required')
        ->assertOk()
        ->assertSee('The provided two factor authentication code was invalid.');
});

test('a member without 2fa can confirm with a passkey on the setup page', function () {
    $user = twoFactorTeamUser($this->team);
    $this->team->update(['is_two_factor_required' => true]);
    $this->actingAs($user)->withSession(['currentTeam' => $this->team]);

    $this->getJson('/passkeys/confirm/options')->assertOk();
    $this->postJson('/passkeys/confirm', [])->assertUnprocessable();
});

test('a member with a password must confirm it before enabling 2fa', function () {
    $user = twoFactorTeamUser($this->team);
    $this->team->update(['is_two_factor_required' => true]);
    $this->actingAs($user)->withSession(['currentTeam' => $this->team]);

    $this->post('/user/two-factor-authentication')->assertRedirect(route('password.confirm'));

    expect($user->fresh()->two_factor_secret)->toBeNull();
});

test('an oauth member without a known password can enable 2fa without a password confirmation', function () {
    $user = twoFactorTeamUser($this->team);
    OauthIdentity::create([
        'user_id' => $user->id,
        'provider' => 'oidc',
        'issuer' => 'https://idp.example.com',
        'provider_user_id' => 'oidc-user-1',
        'email' => $user->email,
    ]);
    $this->team->update(['is_two_factor_required' => true]);
    $this->actingAs($user)->withSession(['currentTeam' => $this->team]);

    $this->from('/two-factor-required')
        ->post('/user/two-factor-authentication')
        ->assertRedirect('/two-factor-required');

    expect($user->fresh()->two_factor_secret)->not->toBeNull();
});

test('an invited member who must set a password can open the password page in a team that requires 2fa', function () {
    $user = twoFactorTeamUser($this->team);
    $user->forceFill(['force_password_reset' => true])->save();
    $this->team->update(['is_two_factor_required' => true]);
    $this->actingAs($user)->withSession(['currentTeam' => $this->team]);

    $this->get('/force-password-reset')->assertOk();
    $this->get('/two-factor-required')->assertRedirect(route('auth.force-password-reset'));
});

test('a member without 2fa can switch from the setup page to a team that does not require 2fa', function () {
    $user = twoFactorTeamUser($this->team);
    $personalTeam = $user->teams()->where('personal_team', true)->firstOrFail();
    $personalTeam->update(['show_boarding' => false]);
    $this->team->update(['is_two_factor_required' => true]);
    $this->actingAs($user)->withSession(['currentTeam' => $this->team]);
    $this->get('/two-factor-required')->assertSee($personalTeam->name);

    $this->post(route('two-factor.required.switch-team'), ['team_id' => $personalTeam->id])
        ->assertRedirect(route('dashboard'));

    expect(data_get(session('currentTeam'), 'id'))->toBe($personalTeam->id);
    $this->get('/profile')->assertOk();
});

test('a member without 2fa cannot switch from the setup page to a team that requires 2fa or is not theirs', function () {
    $user = twoFactorTeamUser($this->team);
    $otherRequiredTeam = Team::factory()->create(['show_boarding' => false, 'is_two_factor_required' => true]);
    $otherRequiredTeam->members()->attach($user->id, ['role' => 'member']);
    $foreignTeam = Team::factory()->create(['show_boarding' => false]);
    $this->team->update(['is_two_factor_required' => true]);
    $this->actingAs($user)->withSession(['currentTeam' => $this->team]);

    $this->post(route('two-factor.required.switch-team'), ['team_id' => $otherRequiredTeam->id])
        ->assertRedirect(route('two-factor.required'));
    $this->post(route('two-factor.required.switch-team'), ['team_id' => $foreignTeam->id])
        ->assertRedirect(route('two-factor.required'));

    expect(data_get(session('currentTeam'), 'id'))->toBe($this->team->id);
});

test('a member without 2fa who switches back to a team that requires 2fa is sent to the setup page again', function () {
    $user = twoFactorTeamUser($this->team);
    $personalTeam = $user->teams()->where('personal_team', true)->firstOrFail();
    $personalTeam->update(['show_boarding' => false]);
    $this->team->update(['is_two_factor_required' => true]);
    $this->actingAs($user);
    session(['currentTeam' => $personalTeam]);

    Livewire::test(SwitchTeam::class)->call('switch_to', $this->team->id);

    expect(data_get(session('currentTeam'), 'id'))->toBe($this->team->id);
    $this->get('/profile')->assertRedirect(route('two-factor.required'));
});

test('a member without 2fa cannot use the canvas of a team that requires 2fa from another team', function () {
    $user = twoFactorTeamUser($this->team, 'admin');
    Project::factory()->create(['team_id' => $this->team->id]);
    $this->team->update(['is_two_factor_required' => true]);
    $this->actingAs($user)->withSession(['currentTeam' => twoFactorPersonalTeam($user)]);

    $this->getJson('/canvas/api/projects', ['X-Canvas-Team' => (string) $this->team->id])
        ->assertForbidden()
        ->assertJsonPath('message', 'Your team requires two-factor authentication. Configure it to continue.');
    $this->postJson('/canvas/api/projects', ['name' => 'created-without-2fa'], ['X-Canvas-Team' => (string) $this->team->id])
        ->assertForbidden();

    expect($this->team->projects()->where('name', 'created-without-2fa')->exists())->toBeFalse();
});

test('a member with 2fa can use the canvas of a team that requires 2fa from another team', function () {
    $user = twoFactorTeamUser($this->team, 'admin', twoFactorEnabled: true);
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->team->update(['is_two_factor_required' => true]);
    $this->actingAs($user)->withSession(['currentTeam' => twoFactorPersonalTeam($user)]);

    $this->getJson('/canvas/api/projects', ['X-Canvas-Team' => (string) $this->team->id])
        ->assertOk()
        ->assertJsonPath('0.uuid', $project->uuid);
});

test('the canvas does not tell a user without 2fa that a team of others requires 2fa', function () {
    $user = twoFactorTeamUser($this->team);
    $foreignTeam = Team::factory()->create(['show_boarding' => false, 'is_two_factor_required' => true]);
    $this->actingAs($user)->withSession(['currentTeam' => $this->team]);

    $this->getJson('/canvas/api/projects', ['X-Canvas-Team' => (string) $foreignTeam->id])->assertUnauthorized();
});

test('a member without 2fa cannot switch to a team that requires 2fa and change it in the same livewire update', function () {
    $user = twoFactorTeamUser($this->team, 'admin');
    $this->team->update(['is_two_factor_required' => true]);
    $this->actingAs($user)->withSession(['currentTeam' => twoFactorPersonalTeam($user)]);
    $page = $this->get('/projects')->assertOk()->getContent();

    twoFactorLivewireUpdate($this, $page, [
        ['switch-team', 'switch_to', [], [$this->team->id]],
        ['project.add-empty', 'submit', ['name' => 'created-without-2fa']],
    ])->assertForbidden();

    expect($this->team->projects()->exists())->toBeFalse()
        ->and(data_get(session('currentTeam'), 'id'))->toBe($this->team->id);
    $this->get('/projects')->assertRedirect(route('two-factor.required'));
});

test('a member without 2fa cannot change a team that requires 2fa from a page that stayed open', function () {
    $user = twoFactorTeamUser($this->team, 'admin');
    $project = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'before']);
    $this->actingAs($user)->withSession(['currentTeam' => $this->team]);
    $page = $this->get("/project/{$project->uuid}/edit")->assertOk()->getContent();
    $this->team->update(['is_two_factor_required' => true]);
    $this->post(route('two-factor.required.switch-team'), ['team_id' => twoFactorPersonalTeam($user)->id])
        ->assertRedirect(route('dashboard'));

    twoFactorLivewireUpdate($this, $page, [['project.edit', 'submit', ['name' => 'changed-without-2fa']]])
        ->assertForbidden();

    expect($project->fresh()->name)->toBe('before');
});

test('a member without 2fa cannot change the settings of a team that requires 2fa from a page that stayed open', function () {
    $user = twoFactorTeamUser($this->team, 'admin');
    $this->actingAs($user)->withSession(['currentTeam' => $this->team]);
    $page = $this->get('/team')->assertOk()->getContent();
    $this->team->update(['is_two_factor_required' => true]);
    $this->post(route('two-factor.required.switch-team'), ['team_id' => twoFactorPersonalTeam($user)->id])
        ->assertRedirect(route('dashboard'));

    twoFactorLivewireUpdate($this, $page, [['team', 'submit', ['is_two_factor_required' => false]]])
        ->assertForbidden();

    expect($this->team->fresh()->is_two_factor_required)->toBeTrue();
});

test('a page that stayed open keeps working after a team switch when its team does not require 2fa', function () {
    $user = twoFactorTeamUser($this->team, 'admin');
    $project = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'before']);
    $this->actingAs($user)->withSession(['currentTeam' => $this->team]);
    $page = $this->get("/project/{$project->uuid}/edit")->assertOk()->getContent();
    $this->withSession(['currentTeam' => twoFactorPersonalTeam($user)]);

    twoFactorLivewireUpdate($this, $page, [['project.edit', 'submit', ['name' => 'after']]])
        ->assertOk();

    expect($project->fresh()->name)->toBe('after');
});

test('an admin who leaves the team cannot change its cloud token in the same livewire update', function (bool $twoFactorEnabled) {
    config()->set('app.maintenance.store', 'array');
    twoFactorTeamUser($this->team, 'owner');
    $user = twoFactorTeamUser($this->team, 'admin', $twoFactorEnabled);
    $token = CloudProviderToken::create(['team_id' => $this->team->id, 'provider' => 'hetzner', 'token' => 'test-token', 'name' => 'before']);
    $this->actingAs($user)->withSession(['currentTeam' => $this->team]);
    $tokenPage = $this->get("/security/cloud-tokens/{$token->uuid}")->assertOk()->getContent();
    $save = ['security.cloud-provider-token.show', 'save', ['name' => 'after']];

    twoFactorLivewireUpdate($this, $tokenPage, [$save])->assertOk();
    expect($token->fresh()->name)->toBe('after');
    $token->fresh()->update(['name' => 'before']);

    $memberRow = Livewire::test(Member::class, ['member' => $user])->html();
    twoFactorLivewireUpdate($this, $memberRow.$tokenPage, [['team.member', 'remove'], $save])->assertForbidden();

    expect($this->team->members()->whereKey($user->id)->exists())->toBeFalse()
        ->and($token->fresh()->name)->toBe('before');
})->with(['with 2fa' => true, 'without 2fa' => false]);

describe('a record of a team that requires 2fa, while another team is open', function () {
    beforeEach(function () {
        config()->set('app.maintenance.store', 'array');
        $this->team->update(['is_two_factor_required' => true]);
        $this->project = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'Closed project']);
        $this->server = Server::factory()->create(['team_id' => $this->team->id, 'name' => 'Closed server']);
        $this->open = function (bool $twoFactorEnabled): User {
            $user = twoFactorTeamUser($this->team, 'owner', $twoFactorEnabled);
            $this->actingAs($user)->withSession(['currentTeam' => twoFactorPersonalTeam($user)]);

            return $user;
        };
    });

    test('a user without 2fa cannot change it', function () {
        ($this->open)(false);

        $this->postJson("/project/{$this->project->uuid}/environments", ['name' => 'staging'])->assertNotFound();
        $this->postJson(route('server.show.save', ['server_uuid' => $this->server->uuid]), ['name' => 'Changed'])->assertNotFound();

        expect($this->project->environments()->where('name', 'staging')->exists())->toBeFalse()
            ->and($this->server->fresh()->name)->toBe('Closed server');
    });

    test('a user with 2fa can change it', function () {
        ($this->open)(true);

        $this->post("/project/{$this->project->uuid}/environments", ['name' => 'staging']);

        expect($this->project->environments()->where('name', 'staging')->exists())->toBeTrue();
    });

    test('policies refuse it for a user without 2fa and allow the open team', function () {
        $user = ($this->open)(false);
        $openTeam = twoFactorPersonalTeam($user);
        $openServer = Server::factory()->create(['team_id' => $openTeam->id]);
        session(['currentTeam' => $openTeam]);
        $request = Request::create('/any-page', 'POST')->setUserResolver(fn () => $user);

        $response = app(RequireTeamTwoFactor::class)->handle($request, fn () => response()->json([
            'closed' => [$user->can('update', $this->project), $user->can('update', $this->server)],
            'open' => $user->can('update', $openServer),
        ]));

        expect($response->getData(true))->toBe(['closed' => [false, false], 'open' => true]);
    });

    test('policies still refuse it for a user without 2fa after the memberships are read again', function () {
        $user = ($this->open)(false);
        $request = Request::create('/any-page', 'POST')->setUserResolver(fn () => $user);

        $response = app(RequireTeamTwoFactor::class)->handle($request, function () use ($user) {
            RequireTeamTwoFactor::refreshTeams($user);

            return response()->json($user->can('update', $this->project) || $user->can('update', $this->server));
        });

        expect($response->getData(true))->toBeFalse();
    });

    test('a user without 2fa still sees it in the team switcher and can switch to the setup page', function () {
        ($this->open)(false);
        $this->get('/profile')->assertOk()->assertSee($this->team->name);

        $page = $this->get('/profile')->getContent();
        twoFactorLivewireUpdate($this, $page, [['switch-team', 'switch_to', [], [$this->team->id]]])->assertOk();

        $this->get('/profile')->assertRedirect(route('two-factor.required'));
    });
});
