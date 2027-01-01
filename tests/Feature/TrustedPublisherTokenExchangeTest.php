<?php

use App\Livewire\Security\ApiTokens;
use App\Models\AuditEvent;
use App\Models\InstanceSettings;
use App\Models\PersonalAccessToken;
use App\Models\Project;
use App\Models\Team;
use App\Models\TrustedPublisher;
use App\Models\User;
use App\Rules\SafeWebhookUrl;
use Firebase\JWT\JWT;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Livewire\Livewire;

uses(RefreshDatabase::class);

const TP_TEST_GITHUB_ISSUER = 'https://token.actions.githubusercontent.com';
const TP_TEST_AUDIENCE = 'https://coolify.example.com';

beforeEach(function () {
    // firebase/php-jwt reads the real clock, so freeze the current time instead of a fixed date.
    $this->freezeTime();
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0, 'is_api_enabled' => true]));
    SafeWebhookUrl::resolveHostsUsing(fn (string $host): array => ['140.82.112.21']);

    $this->signingKey = openssl_pkey_new(['private_key_bits' => 2048]);
    $details = openssl_pkey_get_details($this->signingKey);
    $base64Url = fn (string $value): string => rtrim(strtr(base64_encode($value), '+/', '-_'), '=');
    Http::fake([
        TP_TEST_GITHUB_ISSUER.'/.well-known/openid-configuration' => Http::response([
            'issuer' => TP_TEST_GITHUB_ISSUER,
            'jwks_uri' => TP_TEST_GITHUB_ISSUER.'/.well-known/jwks',
        ]),
        TP_TEST_GITHUB_ISSUER.'/.well-known/jwks' => fn () => ($this->issuerDown ?? false) ? Http::response(null, 503) : Http::response(['keys' => [[
            'kty' => 'RSA', 'kid' => 'key-1', 'alg' => 'RS256', 'use' => 'sig',
            'n' => $base64Url($details['rsa']['n']), 'e' => $base64Url($details['rsa']['e']),
        ]]]),
    ]);

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner->id, ['role' => 'owner']);
    $this->publisher = TrustedPublisher::create([
        'user_id' => $this->owner->id,
        'team_id' => $this->team->id,
        'name' => 'GitHub deploy',
        'issuer' => TP_TEST_GITHUB_ISSUER,
        'audience' => TP_TEST_AUDIENCE,
        'subject' => 'repo:acme/shop:ref:refs/heads/*',
        'claims' => ['repository_id' => '123456'],
        'abilities' => ['read', 'deploy'],
        'scopes' => null,
        'token_ttl_minutes' => 15,
    ]);
});

afterEach(function () {
    SafeWebhookUrl::resolveHostsUsing(null);
});

function githubIdToken(array $overrides = [], $key = null): string
{
    return JWT::encode(array_merge([
        'iss' => TP_TEST_GITHUB_ISSUER,
        'aud' => TP_TEST_AUDIENCE,
        'sub' => 'repo:acme/shop:ref:refs/heads/main',
        'repository_id' => '123456',
        'repository' => 'acme/shop',
        'run_id' => '987',
        'jti' => 'jti-'.uniqid(),
        'iat' => now()->timestamp,
        'exp' => now()->addMinutes(5)->timestamp,
    ], $overrides), $key ?? test()->signingKey, 'RS256', 'key-1');
}

test('a matching CI ID token gets a short-lived token that authenticates API requests', function () {
    $response = $this->postJson('/api/v1/auth/oidc/token', ['token' => githubIdToken()]);

    $response->assertOk()->assertJson(['token_type' => 'Bearer', 'expires_in' => 900]);
    $token = PersonalAccessToken::sole();
    expect($token->tokenable_id)->toBe($this->owner->id)
        ->and((int) $token->team_id)->toBe($this->team->id)
        ->and($token->abilities)->toBe(['read', 'deploy'])
        ->and($token->trusted_publisher_id)->toBe($this->publisher->id)
        ->and($token->expires_at->getTimestamp())->toBe(now()->addMinutes(15)->getTimestamp());

    $this->withToken($response->json('access_token'))->getJson('/api/v1/version')->assertOk();
});

test('a publisher restricted to one project issues a token that reaches only that project', function () {
    $shop = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'shop']);
    $blog = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'blog']);
    $this->publisher->update(['scopes' => [['scope' => 'project', 'uuid' => $shop->uuid]]]);

    $accessToken = $this->postJson('/api/v1/auth/oidc/token', ['token' => githubIdToken()])->assertOk()->json('access_token');

    expect(PersonalAccessToken::sole()->scopes)->toBe([['scope' => 'project', 'uuid' => $shop->uuid]]);
    $this->withToken($accessToken)->getJson("/api/v1/projects/{$shop->uuid}")->assertOk()->assertJsonPath('uuid', $shop->uuid);
    $this->withToken($accessToken)->getJson("/api/v1/projects/{$blog->uuid}")->assertNotFound();
});

test('the issued token stops working after its lifetime', function () {
    $accessToken = $this->postJson('/api/v1/auth/oidc/token', ['token' => githubIdToken()])->json('access_token');

    $this->travel(16)->minutes();

    $this->withToken($accessToken)->getJson('/api/v1/version')->assertUnauthorized();
});

test('a token that no publisher accepts gets no API token', function (Closure $idToken) {
    $this->postJson('/api/v1/auth/oidc/token', ['token' => $idToken()])
        ->assertUnauthorized()
        ->assertJsonStructure(['message']);

    expect(PersonalAccessToken::count())->toBe(0);
})->with([
    'other branch prefix' => fn () => githubIdToken(['sub' => 'repo:acme/shop:pull_request']),
    'other repository' => fn () => githubIdToken(['sub' => 'repo:evil/shop:ref:refs/heads/main']),
    'other repository id' => fn () => githubIdToken(['repository_id' => '999']),
    'other audience' => fn () => githubIdToken(['aud' => 'https://other.example.com']),
    'expired' => fn () => githubIdToken(['exp' => now()->subMinutes(5)->timestamp, 'iat' => now()->subMinutes(10)->timestamp]),
    'signed by another key' => fn () => githubIdToken([], openssl_pkey_new(['private_key_bits' => 2048])),
    'unknown issuer' => fn () => githubIdToken(['iss' => 'https://attacker.example.com']),
    'no jti' => fn () => githubIdToken(['jti' => null]),
    'not a JWT' => fn () => 'not-a-jwt',
]);

test('a publisher with the immutable GitHub subject format accepts a matching token', function () {
    // Format of repositories created after 2026-07-15: https://docs.github.com/en/actions/reference/security/oidc
    $this->publisher->update(['subject' => 'repo:acme@5845193/shop@123456:ref:refs/heads/main']);

    $this->postJson('/api/v1/auth/oidc/token', [
        'token' => githubIdToken(['sub' => 'repo:acme@5845193/shop@123456:ref:refs/heads/main']),
    ])->assertOk();

    expect(PersonalAccessToken::count())->toBe(1);
});

test('a valid token that no publisher matches records its verified subject in the audit log', function () {
    $this->postJson('/api/v1/auth/oidc/token', [
        'token' => githubIdToken(['sub' => 'repo:acme@5845193/shop@123456:ref:refs/heads/main']),
    ])->assertUnauthorized();

    $event = AuditEvent::query()->where('event', 'api.trusted_publisher.token_rejected')->sole();
    expect($event->metadata['reason'])->toBe('no_matching_publisher')
        ->and($event->metadata['detail'])->toBe('Verified subject: repo:acme@5845193/shop@123456:ref:refs/heads/main');
});

test('refusals with different verified subjects each get an audit row within the deduplication window', function () {
    foreach (['repo:acme/blog:ref:refs/heads/main', 'repo:acme/blog:ref:refs/heads/main', 'repo:acme/docs:ref:refs/heads/main'] as $subject) {
        $this->postJson('/api/v1/auth/oidc/token', ['token' => githubIdToken(['sub' => $subject])])->assertUnauthorized();
    }

    expect(AuditEvent::query()->where('event', 'api.trusted_publisher.token_rejected')->orderBy('id')->pluck('metadata')->pluck('detail')->all())->toBe([
        'Verified subject: repo:acme/blog:ref:refs/heads/main',
        'Verified subject: repo:acme/docs:ref:refs/heads/main',
    ]);
});

test('refusals from different issuers each get an audit row within the deduplication window', function () {
    foreach (['https://ci-one.example.com', 'https://ci-one.example.com', 'https://ci-two.example.com'] as $issuer) {
        $this->postJson('/api/v1/auth/oidc/token', ['token' => githubIdToken(['iss' => $issuer])])->assertUnauthorized();
    }

    expect(AuditEvent::query()->where('event', 'api.trusted_publisher.token_rejected')->orderBy('id')->pluck('metadata')->pluck('issuer')->all())->toBe([
        'https://ci-one.example.com',
        'https://ci-two.example.com',
    ]);
});

test('an unknown issuer is never fetched', function () {
    $this->postJson('/api/v1/auth/oidc/token', ['token' => githubIdToken(['iss' => 'https://attacker.example.com'])])
        ->assertUnauthorized();

    Http::assertNothingSent();
});

test('an ID token can be exchanged only once', function () {
    $idToken = githubIdToken();

    $this->postJson('/api/v1/auth/oidc/token', ['token' => $idToken])->assertOk();
    $this->postJson('/api/v1/auth/oidc/token', ['token' => $idToken])->assertUnauthorized();

    expect(PersonalAccessToken::count())->toBe(1);
});

test('a failed key refresh keeps the cached keys for tokens with a known key', function () {
    $this->postJson('/api/v1/auth/oidc/token', ['token' => githubIdToken()])->assertOk();
    $this->issuerDown = true;

    $unknownKeyToken = JWT::encode(['iss' => TP_TEST_GITHUB_ISSUER, 'aud' => TP_TEST_AUDIENCE, 'exp' => now()->addMinutes(5)->timestamp], $this->signingKey, 'RS256', 'key-2');
    $this->postJson('/api/v1/auth/oidc/token', ['token' => $unknownKeyToken])->assertUnauthorized();
    $this->postJson('/api/v1/auth/oidc/token', ['token' => githubIdToken()])->assertOk();

    expect(PersonalAccessToken::count())->toBe(2);
});

test('a token that publishers of two teams match is refused and can be exchanged when one publisher is gone', function () {
    $otherTeam = Team::factory()->create();
    $otherTeam->members()->attach($this->owner->id, ['role' => 'owner']);
    $otherPublisher = $this->publisher->replicate(['uuid'])->fill(['team_id' => $otherTeam->id]);
    $otherPublisher->save();
    $idToken = githubIdToken();

    $this->postJson('/api/v1/auth/oidc/token', ['token' => $idToken])->assertUnauthorized();

    expect(PersonalAccessToken::count())->toBe(0)
        ->and(AuditEvent::query()->where('event', 'api.trusted_publisher.token_rejected')->sole()->metadata['reason'])->toBe('ambiguous_publisher');

    $otherPublisher->delete();
    $this->postJson('/api/v1/auth/oidc/token', ['token' => $idToken])->assertOk();
    expect((int) PersonalAccessToken::sole()->team_id)->toBe($this->team->id);
});

test('a job that names its publisher gets a token although a publisher of another team matches', function () {
    $otherTeam = Team::factory()->create();
    $otherTeam->members()->attach($this->owner->id, ['role' => 'owner']);
    $this->publisher->replicate(['uuid'])->fill(['team_id' => $otherTeam->id])->save();

    $this->postJson('/api/v1/auth/oidc/token', ['token' => githubIdToken(), 'publisher' => $this->publisher->uuid])->assertOk();

    expect((int) PersonalAccessToken::sole()->team_id)->toBe($this->team->id);
});

test('a named publisher accepts only a token that matches it', function (Closure $request) {
    $this->postJson('/api/v1/auth/oidc/token', $request->call($this))->assertUnauthorized();

    expect(PersonalAccessToken::count())->toBe(0);
})->with([
    'an unknown publisher' => [fn () => ['token' => githubIdToken(), 'publisher' => 'missing-publisher']],
    'a token of another repository' => [fn () => ['token' => githubIdToken(['sub' => 'repo:evil/shop:ref:refs/heads/main']), 'publisher' => $this->publisher->uuid]],
]);

test('an ID token cannot be exchanged again after the cache is cleared', function () {
    $idToken = githubIdToken();

    $this->postJson('/api/v1/auth/oidc/token', ['token' => $idToken])->assertOk();
    Cache::flush();
    $this->postJson('/api/v1/auth/oidc/token', ['token' => $idToken])->assertUnauthorized();

    expect(PersonalAccessToken::count())->toBe(1);
});

test('a refused exchange does not use up the ID token', function () {
    $idToken = githubIdToken();
    $this->team->members()->detach($this->owner->id);
    $this->postJson('/api/v1/auth/oidc/token', ['token' => $idToken])->assertUnauthorized();

    $this->team->members()->attach($this->owner->id, ['role' => 'owner']);
    $this->postJson('/api/v1/auth/oidc/token', ['token' => $idToken])->assertOk();
});

test('a publisher whose owner left the team issues no token', function () {
    $this->team->members()->detach($this->owner->id);

    $this->postJson('/api/v1/auth/oidc/token', ['token' => githubIdToken()])->assertUnauthorized();

    expect(PersonalAccessToken::count())->toBe(0);
});

test('the exchange is refused while the API is disabled', function () {
    InstanceSettings::get()->is_api_enabled = false;

    $this->postJson('/api/v1/auth/oidc/token', ['token' => githubIdToken()])->assertForbidden();
});

test('the exchange needs a token in the request', function () {
    $this->postJson('/api/v1/auth/oidc/token', [])->assertUnprocessable()->assertJsonValidationErrors('token');
});

test('deleting a publisher revokes its issued tokens at once', function () {
    $accessToken = $this->postJson('/api/v1/auth/oidc/token', ['token' => githubIdToken()])->json('access_token');
    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);

    Livewire::test(ApiTokens::class)->call('deleteTrustedPublisher', $this->publisher->id);

    expect(TrustedPublisher::count())->toBe(0);
    $this->app['auth']->forgetGuards();
    $this->withToken($accessToken)->getJson('/api/v1/version')->assertUnauthorized();
});

test('a user creates a trusted publisher with deploy access', function () {
    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);

    Livewire::test(ApiTokens::class)
        ->set('publisherForm.description', 'GitLab deploy')
        ->set('publisherForm.issuerPreset', 'gitlab')
        ->set('publisherForm.audience', TP_TEST_AUDIENCE)
        ->set('publisherForm.subject', 'project_path:acme/shop:ref_type:branch:ref:main')
        ->set('publisherForm.claims', "project_id = 42\nnamespace_path=acme")
        ->set('publisherForm.tokenTtlMinutes', 10)
        ->set('publisherForm.permissions', ['deploy'])
        ->call('addTrustedPublisher')
        ->assertHasNoErrors();

    $publisher = TrustedPublisher::query()->where('name', 'GitLab deploy')->sole();
    expect($publisher->only(['user_id', 'team_id', 'issuer', 'audience', 'subject', 'claims', 'abilities', 'scopes', 'token_ttl_minutes']))->toBe([
        'user_id' => $this->owner->id,
        'team_id' => $this->team->id,
        'issuer' => 'https://gitlab.com',
        'audience' => TP_TEST_AUDIENCE,
        'subject' => 'project_path:acme/shop:ref_type:branch:ref:main',
        'claims' => ['project_id' => '42', 'namespace_path' => 'acme'],
        'abilities' => ['deploy'],
        'scopes' => null,
        'token_ttl_minutes' => 10,
    ]);
});

test('a trusted publisher cannot have unsafe settings', function (string $field, mixed $value) {
    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);

    Livewire::test(ApiTokens::class)
        ->set('publisherForm.description', 'Unsafe publisher')
        ->set('publisherForm.subject', 'repo:acme/shop:ref:refs/heads/main')
        ->set("publisherForm.{$field}", $value)
        ->call('addTrustedPublisher')
        ->assertDispatched('error');

    expect(TrustedPublisher::query()->where('name', 'Unsafe publisher')->exists())->toBeFalse();
})->with([
    'root permission' => ['permissions', ['root']],
    'terminal permission' => ['permissions', ['terminal']],
    'subject that matches every workflow' => ['subject', '*'],
    'subject claim in the extra claims' => ['claims', 'sub=repo:evil/*'],
    'lifetime over one hour' => ['tokenTtlMinutes', 61],
]);

test('a custom issuer must not point to a private address that the instance admin did not allow', function (string $address) {
    SafeWebhookUrl::resolveHostsUsing(fn (string $host): array => [$address]);
    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);

    Livewire::test(ApiTokens::class)
        ->set('publisherForm.description', 'Internal publisher')
        ->set('publisherForm.issuerPreset', 'custom')
        ->set('publisherForm.customIssuer', 'https://issuer.internal.example')
        ->set('publisherForm.subject', 'repo:acme/shop:ref:refs/heads/main')
        ->call('addTrustedPublisher')
        ->assertDispatched('error', fn (string $event, array $params) => str_contains($params[0], 'local or private address'));

    expect(TrustedPublisher::query()->where('name', 'Internal publisher')->exists())->toBeFalse();
})->with([
    'loopback' => ['127.0.0.1'],
    'private network' => ['10.0.0.5'],
]);

test('a custom issuer can point to a private address that the instance admin allowed', function () {
    SafeWebhookUrl::resolveHostsUsing(fn (string $host): array => ['10.0.0.5']);
    InstanceSettings::query()->whereKey(0)->update(['webhook_allowed_internal_hosts' => json_encode(['issuer.internal.example'])]);
    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);

    Livewire::test(ApiTokens::class)
        ->set('publisherForm.description', 'Internal publisher')
        ->set('publisherForm.issuerPreset', 'custom')
        ->set('publisherForm.customIssuer', 'https://issuer.internal.example')
        ->set('publisherForm.audience', TP_TEST_AUDIENCE)
        ->set('publisherForm.subject', 'repo:acme/shop:ref:refs/heads/main')
        ->set('publisherForm.permissions', ['deploy'])
        ->call('addTrustedPublisher')
        ->assertHasNoErrors()
        ->assertNotDispatched('error');

    expect(TrustedPublisher::query()->where('name', 'Internal publisher')->value('issuer'))->toBe('https://issuer.internal.example');
});

test('the exchange fetches the keys of a private issuer only when the instance admin allowed it', function () {
    $issuer = 'https://issuer.internal.example';
    SafeWebhookUrl::resolveHostsUsing(fn (string $host): array => $host === 'issuer.internal.example' ? ['10.0.0.5'] : ['140.82.112.21']);
    $this->publisher->update(['issuer' => $issuer]);
    $jwks = Http::get(TP_TEST_GITHUB_ISSUER.'/.well-known/jwks')->json();
    Http::fake([
        $issuer.'/.well-known/openid-configuration' => Http::response(['issuer' => $issuer, 'jwks_uri' => $issuer.'/jwks']),
        $issuer.'/jwks' => Http::response($jwks),
    ]);

    $this->postJson('/api/v1/auth/oidc/token', ['token' => githubIdToken(['iss' => $issuer])])->assertUnauthorized();
    Http::assertNotSent(fn ($request) => str_starts_with($request->url(), $issuer));

    InstanceSettings::query()->whereKey(0)->update(['webhook_allowed_internal_hosts' => json_encode(['issuer.internal.example'])]);
    $this->postJson('/api/v1/auth/oidc/token', ['token' => githubIdToken(['iss' => $issuer])])->assertOk();
});

test('a user cannot delete a trusted publisher of another user', function () {
    $admin = User::factory()->create();
    $this->team->members()->attach($admin->id, ['role' => 'admin']);
    $this->actingAs($admin);
    session(['currentTeam' => $this->team]);

    Livewire::test(ApiTokens::class)->call('deleteTrustedPublisher', $this->publisher->id);

    expect(TrustedPublisher::whereKey($this->publisher->id)->exists())->toBeTrue();
});

test('a user cannot delete their trusted publisher of another team while the session is in their own team', function () {
    $ownTeam = Team::factory()->create();
    $ownTeam->members()->attach($this->owner->id, ['role' => 'owner']);
    $this->actingAs($this->owner);
    session(['currentTeam' => $ownTeam]);

    Livewire::test(ApiTokens::class)->call('deleteTrustedPublisher', $this->publisher->id);

    expect(TrustedPublisher::whereKey($this->publisher->id)->exists())->toBeTrue();
});

test('a member cannot create a publisher with more access than the member has', function () {
    $member = User::factory()->create();
    $this->team->members()->attach($member->id, ['role' => 'member', 'access' => json_encode([])]);
    $this->actingAs($member);
    session(['currentTeam' => $this->team]);

    Livewire::test(ApiTokens::class)
        ->set('publisherForm.description', 'Member publisher')
        ->set('publisherForm.subject', 'repo:acme/shop:ref:refs/heads/main')
        ->set('publisherForm.permissions', ['write'])
        ->call('addTrustedPublisher')
        ->assertDispatched('error');

    expect(TrustedPublisher::query()->where('name', 'Member publisher')->exists())->toBeFalse();
});
