<?php

use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\TrustedPublisher;
use App\Models\User;
use App\Rules\SafeWebhookUrl;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Inertia\Testing\AssertableInertia;

uses(RefreshDatabase::class);

/*
 * The trusted publisher endpoints of the Svelte API token page (Web\Security\ApiTokenController), which run the same
 * CreateTrustedPublisher action as Livewire\Security\ApiTokens.
 */

beforeEach(function () {
    config()->set('app.maintenance.store', 'array');
    config()->set('ui.stack', 'svelte');
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->updateOrCreate(['id' => 0], ['is_api_enabled' => true]));
    SafeWebhookUrl::resolveHostsUsing(fn (string $host): array => ['140.82.112.21']);

    $this->team = Team::factory()->create(['show_boarding' => false]);
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner->id, ['role' => 'owner']);
});

function trustedPublisherWebBody(array $overrides = []): array
{
    return [
        'description' => 'GitLab deploy',
        'permissions' => ['deploy'],
        'scopeMode' => 'team',
        'selectedScopes' => [],
        'issuerPreset' => 'gitlab',
        'customIssuer' => '',
        'audience' => 'https://coolify.example.com',
        'subject' => 'project_path:acme/shop:ref_type:branch:ref:main',
        'claims' => "project_id = 42\nnamespace_path=acme",
        'tokenTtlMinutes' => 10,
        ...$overrides,
    ];
}

function trustedPublisherOf(User $user, Team $team, string $name = 'GitHub deploy'): TrustedPublisher
{
    return TrustedPublisher::create([
        'user_id' => $user->id, 'team_id' => $team->id, 'name' => $name, 'issuer' => TrustedPublisher::GITHUB_ISSUER,
        'audience' => 'https://coolify.example.com', 'subject' => 'repo:acme/shop:ref:refs/heads/*', 'claims' => null,
        'abilities' => ['deploy'], 'scopes' => null, 'token_ttl_minutes' => 15,
    ]);
}

test('an owner creates a trusted publisher from the Svelte page', function () {
    $this->actingAs($this->owner)->withSession(['currentTeam' => $this->team])
        ->postJson(route('security.api-tokens.publishers.store'), trustedPublisherWebBody())
        ->assertOk()
        ->assertJsonPath('toast.description', 'Trusted publisher created.');

    expect(TrustedPublisher::query()->sole()->only(['user_id', 'team_id', 'name', 'issuer', 'subject', 'claims', 'abilities', 'scopes', 'token_ttl_minutes']))->toBe([
        'user_id' => $this->owner->id,
        'team_id' => $this->team->id,
        'name' => 'GitLab deploy',
        'issuer' => 'https://gitlab.com',
        'subject' => 'project_path:acme/shop:ref_type:branch:ref:main',
        'claims' => ['project_id' => '42', 'namespace_path' => 'acme'],
        'abilities' => ['deploy'],
        'scopes' => null,
        'token_ttl_minutes' => 10,
    ]);
});

test('the Svelte page refuses an unsafe trusted publisher', function (array $overrides, int $status) {
    $this->actingAs($this->owner)->withSession(['currentTeam' => $this->team])
        ->postJson(route('security.api-tokens.publishers.store'), trustedPublisherWebBody($overrides))
        ->assertStatus($status);

    expect(TrustedPublisher::query()->exists())->toBeFalse();
})->with([
    'root permission' => [['permissions' => ['root']], 200],
    'terminal permission' => [['permissions' => ['terminal']], 200],
    'subject that matches every workflow' => [['subject' => '*'], 422],
    'subject claim in the extra claims' => [['claims' => 'sub=repo:evil/*'], 422],
    'lifetime over one hour' => [['tokenTtlMinutes' => 61], 422],
    'custom issuer on a private address' => [['issuerPreset' => 'custom', 'customIssuer' => 'https://10.0.0.5'], 422],
]);

test('a member cannot create a publisher with more access than the member has', function () {
    $member = User::factory()->create();
    $this->team->members()->attach($member->id, ['role' => 'member', 'access' => json_encode([])]);

    $this->actingAs($member)->withSession(['currentTeam' => $this->team])
        ->postJson(route('security.api-tokens.publishers.store'), trustedPublisherWebBody(['permissions' => ['write']]))
        ->assertJsonPath('failed', true);

    expect(TrustedPublisher::query()->exists())->toBeFalse();
});

test('deleting a publisher from the Svelte page revokes its issued tokens', function () {
    $publisher = trustedPublisherOf($this->owner, $this->team);
    $token = $this->owner->createToken('issued', ['deploy'], now()->addMinutes(15), $this->team->id)->accessToken;
    $token->forceFill(['trusted_publisher_id' => $publisher->id])->save();

    $this->actingAs($this->owner)->withSession(['currentTeam' => $this->team])
        ->postJson(route('security.api-tokens.publishers.destroy', ['publisher_id' => $publisher->id]))
        ->assertOk();

    expect(TrustedPublisher::query()->exists())->toBeFalse()
        ->and($token->fresh())->toBeNull();
});

test('a user cannot delete a trusted publisher of another user or of another team', function () {
    $admin = User::factory()->create();
    $this->team->members()->attach($admin->id, ['role' => 'admin']);
    $ownTeam = Team::factory()->create(['show_boarding' => false]);
    $ownTeam->members()->attach($this->owner->id, ['role' => 'owner']);
    $publisher = trustedPublisherOf($this->owner, $this->team);

    $this->actingAs($admin)->withSession(['currentTeam' => $this->team])
        ->postJson(route('security.api-tokens.publishers.destroy', ['publisher_id' => $publisher->id]))
        ->assertNotFound();
    $this->actingAs($this->owner)->withSession(['currentTeam' => $ownTeam])
        ->postJson(route('security.api-tokens.publishers.destroy', ['publisher_id' => $publisher->id]))
        ->assertNotFound();

    expect($publisher->fresh())->not->toBeNull();
});

test('the Svelte page lists only the own publishers and offers terminal permissions only to admins', function () {
    $member = User::factory()->create();
    $this->team->members()->attach($member->id, ['role' => 'member']);
    trustedPublisherOf($this->owner, $this->team, 'Owner publisher');
    trustedPublisherOf($member, $this->team, 'Member publisher');

    $this->actingAs($this->owner)->withSession(['currentTeam' => $this->team])
        ->get(route('security.api-tokens'))
        ->assertInertia(fn (AssertableInertia $page) => $page->component('Security/ApiTokens')
            ->where('canUse.terminal', true)
            ->has('trustedPublishers', 1)
            ->where('trustedPublishers.0.name', 'Owner publisher'));

    $this->actingAs($member)->withSession(['currentTeam' => $this->team])
        ->get(route('security.api-tokens'))
        ->assertInertia(fn (AssertableInertia $page) => $page->where('canUse.terminal', false)
            ->where('trustedPublishers.0.name', 'Member publisher'));
});
