<?php

use App\Models\GithubApp;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Team;
use App\Models\User;
use App\Rules\SafeExternalUrl;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('app.maintenance.driver', 'file');
    config()->set('cache.default', 'array');

    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);

    // Create a team with owner
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);

    // Create an API token for the user
    $this->token = $this->user->createToken('test-token', ['*']);
    $this->bearerToken = $this->token->plainTextToken;

    // Create a private key for the team
    $this->privateKey = PrivateKey::create([
        'name' => 'Test Key',
        'private_key' => validGithubAppsApiPrivateKey(),
        'team_id' => $this->team->id,
    ]);
});

function createGithubAppsApiToken($context, array $abilities): string
{
    session(['currentTeam' => $context->team]);

    return $context->user->createToken('github-apps-test-token', $abilities)->plainTextToken;
}

/**
 * Generate a temporary 2048-bit RSA private key for GitHub Apps API tests.
 *
 * Generated in-process so tests do not depend on external files or secrets;
 * the key is used only as a signing fixture and is never persisted.
 *
 * @return string PEM-encoded RSA private key
 */
function validGithubAppsApiPrivateKey(): string
{
    $key = openssl_pkey_new([
        'private_key_bits' => 2048,
        'private_key_type' => OPENSSL_KEYTYPE_RSA,
    ]);

    openssl_pkey_export($key, $privateKey);

    return $privateKey;
}

describe('GET /api/v1/github-apps', function () {
    test('returns 401 when not authenticated', function () {
        $response = $this->getJson('/api/v1/github-apps');

        $response->assertStatus(401);
    });

    test('returns empty array when no github apps exist', function () {
        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->getJson('/api/v1/github-apps');

        $response->assertStatus(200);
        $response->assertJson([]);
    });

    test('returns team github apps', function () {
        // Create a GitHub app for the team
        $githubApp = GithubApp::create([
            'name' => 'Test GitHub App',
            'api_url' => 'https://api.github.com',
            'html_url' => 'https://github.com',
            'app_id' => 12345,
            'installation_id' => 67890,
            'client_id' => 'test-client-id',
            'client_secret' => 'test-client-secret',
            'webhook_secret' => 'test-webhook-secret',
            'private_key_id' => $this->privateKey->id,
            'team_id' => $this->team->id,
            'is_system_wide' => false,
            'is_public' => false,
        ]);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->getJson('/api/v1/github-apps');

        $response->assertStatus(200);
        $response->assertJsonCount(1);
        $response->assertJsonFragment([
            'name' => 'Test GitHub App',
            'app_id' => 12345,
        ]);
    });

    test('does not return sensitive data for read tokens', function () {
        // Create a GitHub app
        GithubApp::create([
            'name' => 'Test GitHub App',
            'api_url' => 'https://api.github.com',
            'html_url' => 'https://github.com',
            'app_id' => 12345,
            'installation_id' => 67890,
            'client_id' => 'test-client-id',
            'client_secret' => 'secret-should-be-hidden',
            'webhook_secret' => 'webhook-secret-should-be-hidden',
            'private_key_id' => $this->privateKey->id,
            'team_id' => $this->team->id,
        ]);

        $readToken = createGithubAppsApiToken($this, ['read']);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$readToken,
        ])->getJson('/api/v1/github-apps');

        $response->assertStatus(200);
        $json = $response->json();

        // Ensure sensitive data is not present
        expect($json[0])->not->toHaveKey('client_secret');
        expect($json[0])->not->toHaveKey('webhook_secret');
    });

    test('returns sensitive data for read sensitive tokens', function () {
        GithubApp::create([
            'name' => 'Sensitive GitHub App',
            'api_url' => 'https://api.github.com',
            'html_url' => 'https://github.com',
            'app_id' => 12345,
            'installation_id' => 67890,
            'client_id' => 'test-client-id',
            'client_secret' => 'secret-should-be-visible',
            'webhook_secret' => 'webhook-secret-should-be-visible',
            'private_key_id' => $this->privateKey->id,
            'team_id' => $this->team->id,
        ]);

        $sensitiveToken = createGithubAppsApiToken($this, ['read', 'read:sensitive']);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$sensitiveToken,
        ])->getJson('/api/v1/github-apps');

        $response->assertSuccessful();
        $response->assertJsonFragment([
            'client_secret' => 'secret-should-be-visible',
            'webhook_secret' => 'webhook-secret-should-be-visible',
        ]);
    });

    test('returns system-wide github apps', function () {
        // Create a system-wide GitHub app
        $systemApp = GithubApp::create([
            'name' => 'System GitHub App',
            'api_url' => 'https://api.github.com',
            'html_url' => 'https://github.com',
            'app_id' => 11111,
            'installation_id' => 22222,
            'client_id' => 'system-client-id',
            'client_secret' => 'system-secret',
            'webhook_secret' => 'system-webhook',
            'private_key_id' => $this->privateKey->id,
            'team_id' => $this->team->id,
            'is_system_wide' => true,
        ]);

        // Create another team and user
        $otherTeam = Team::factory()->create();
        $otherUser = User::factory()->create();
        $otherTeam->members()->attach($otherUser->id, ['role' => 'owner']);
        session(['currentTeam' => $otherTeam]);
        $otherToken = $otherUser->createToken('other-token', ['*']);

        // System-wide apps should be visible to other teams
        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$otherToken->plainTextToken,
        ])->getJson('/api/v1/github-apps');

        $response->assertStatus(200);
        $response->assertJsonFragment([
            'name' => 'System GitHub App',
            'is_system_wide' => true,
        ]);
    });

    test('does not return system-wide github app secrets owned by another team', function () {
        $otherTeam = Team::factory()->create();
        $otherPrivateKey = PrivateKey::create([
            'name' => 'System Key',
            'private_key' => validGithubAppsApiPrivateKey(),
            'team_id' => $otherTeam->id,
        ]);
        GithubApp::create([
            'name' => 'Foreign System GitHub App',
            'api_url' => 'https://api.github.com',
            'html_url' => 'https://github.com',
            'app_id' => 11111,
            'installation_id' => 22222,
            'client_id' => 'system-client-id',
            'client_secret' => 'foreign-client-secret',
            'webhook_secret' => 'foreign-webhook-secret',
            'private_key_id' => $otherPrivateKey->id,
            'team_id' => $otherTeam->id,
            'is_system_wide' => true,
        ]);

        $sensitiveToken = createGithubAppsApiToken($this, ['read', 'read:sensitive']);

        $response = $this->withToken($sensitiveToken)
            ->getJson('/api/v1/github-apps')
            ->assertSuccessful()
            ->assertJsonFragment(['name' => 'Foreign System GitHub App']);

        expect($response->json('0'))
            ->not->toHaveKey('client_secret')
            ->not->toHaveKey('webhook_secret');
    });

    test('does not return other teams github apps', function () {
        // Create a GitHub app for this team
        GithubApp::create([
            'name' => 'Team 1 App',
            'api_url' => 'https://api.github.com',
            'html_url' => 'https://github.com',
            'app_id' => 11111,
            'installation_id' => 22222,
            'client_id' => 'team1-client-id',
            'client_secret' => 'team1-secret',
            'webhook_secret' => 'team1-webhook',
            'private_key_id' => $this->privateKey->id,
            'team_id' => $this->team->id,
            'is_system_wide' => false,
        ]);

        // Create another team with a GitHub app
        $otherTeam = Team::factory()->create();
        $otherPrivateKey = PrivateKey::create([
            'name' => 'Other Key',
            'private_key' => validGithubAppsApiPrivateKey(),
            'team_id' => $otherTeam->id,
        ]);
        GithubApp::create([
            'name' => 'Team 2 App',
            'api_url' => 'https://api.github.com',
            'html_url' => 'https://github.com',
            'app_id' => 33333,
            'installation_id' => 44444,
            'client_id' => 'team2-client-id',
            'client_secret' => 'team2-secret',
            'webhook_secret' => 'team2-webhook',
            'private_key_id' => $otherPrivateKey->id,
            'team_id' => $otherTeam->id,
            'is_system_wide' => false,
        ]);

        // Request from first team should only see their app
        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->getJson('/api/v1/github-apps');

        $response->assertStatus(200);
        $response->assertJsonCount(1);
        $response->assertJsonFragment(['name' => 'Team 1 App']);
        $response->assertJsonMissing(['name' => 'Team 2 App']);
    });

    test('returns correct response structure', function () {
        GithubApp::create([
            'name' => 'Test App',
            'api_url' => 'https://api.github.com',
            'html_url' => 'https://github.com',
            'custom_user' => 'git',
            'custom_port' => 22,
            'app_id' => 12345,
            'installation_id' => 67890,
            'client_id' => 'client-id',
            'client_secret' => 'secret',
            'webhook_secret' => 'webhook',
            'private_key_id' => $this->privateKey->id,
            'team_id' => $this->team->id,
        ]);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->getJson('/api/v1/github-apps');

        $response->assertStatus(200);
        $response->assertJsonStructure([
            [
                'id',
                'uuid',
                'name',
                'api_url',
                'html_url',
                'custom_user',
                'custom_port',
                'app_id',
                'installation_id',
                'client_id',
                'private_key_id',
                'team_id',
                'type',
            ],
        ]);
    });
});

describe('GitHub app API url normalization', function () {
    test('normalizes ghe dot com api url when creating github apps', function () {
        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->postJson('/api/v1/github-apps', [
            'name' => 'GHE App',
            'organization' => '/octocorp/',
            'html_url' => 'https://github.ghe.com',
            'app_id' => 12345,
            'installation_id' => 67890,
            'client_id' => 'test-client-id',
            'client_secret' => 'test-client-secret',
            'webhook_secret' => 'test-webhook-secret',
            'private_key_uuid' => $this->privateKey->uuid,
        ]);

        $response->assertCreated()
            ->assertJsonFragment([
                'organization' => 'octocorp',
                'api_url' => 'https://api.github.ghe.com',
                'html_url' => 'https://github.ghe.com',
            ]);
    });

    test('preserves provided api url when creating github apps', function () {
        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->postJson('/api/v1/github-apps', [
            'name' => 'GHE App',
            'organization' => '/octocorp/',
            'api_url' => 'https://github.com/api/v3',
            'html_url' => 'https://github.com',
            'app_id' => 12345,
            'installation_id' => 67890,
            'client_id' => 'test-client-id',
            'client_secret' => 'test-client-secret',
            'webhook_secret' => 'test-webhook-secret',
            'private_key_uuid' => $this->privateKey->uuid,
        ]);

        $response->assertCreated()
            ->assertJsonFragment([
                'organization' => 'octocorp',
                'api_url' => 'https://github.com/api/v3',
                'html_url' => 'https://github.com',
            ]);
    });

    test('preserves provided api url when updating github apps', function () {
        $githubApp = GithubApp::create([
            'name' => 'GHE App',
            'api_url' => 'https://github.company.internal/api/v3',
            'html_url' => 'https://github.company.internal',
            'app_id' => 12345,
            'installation_id' => 67890,
            'client_id' => 'test-client-id',
            'client_secret' => 'test-client-secret',
            'webhook_secret' => 'test-webhook-secret',
            'private_key_id' => $this->privateKey->id,
            'team_id' => $this->team->id,
            'is_system_wide' => false,
            'is_public' => false,
        ]);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->patchJson("/api/v1/github-apps/{$githubApp->id}", [
            'html_url' => 'https://github.com',
            'api_url' => 'https://github.com/api/v3',
        ]);

        $response->assertSuccessful()
            ->assertJsonPath('data.api_url', 'https://github.com/api/v3');
    });

    test('preserves provided api url when updating api url only', function () {
        $githubApp = GithubApp::create([
            'name' => 'GHE App',
            'api_url' => 'https://api.github.com',
            'html_url' => 'https://github.com',
            'app_id' => 12345,
            'installation_id' => 67890,
            'client_id' => 'test-client-id',
            'client_secret' => 'test-client-secret',
            'webhook_secret' => 'test-webhook-secret',
            'private_key_id' => $this->privateKey->id,
            'team_id' => $this->team->id,
            'is_system_wide' => false,
            'is_public' => false,
        ]);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->patchJson("/api/v1/github-apps/{$githubApp->id}", [
            'api_url' => 'https://github.com/api/v3',
        ]);

        $response->assertSuccessful()
            ->assertJsonPath('data.api_url', 'https://github.com/api/v3');
    });

    test('rejects invalid organization when creating github apps', function () {
        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->postJson('/api/v1/github-apps', [
            'name' => 'GHE App',
            'organization' => 'octo/corp',
            'api_url' => 'https://api.octocorp.ghe.com',
            'html_url' => 'https://octocorp.ghe.com',
            'app_id' => 12345,
            'installation_id' => 67890,
            'client_id' => 'test-client-id',
            'client_secret' => 'test-client-secret',
            'webhook_secret' => 'test-webhook-secret',
            'private_key_uuid' => $this->privateKey->uuid,
        ]);

        $response->assertUnprocessable()
            ->assertJsonValidationErrors(['organization']);
    });

    test('loads repositories and branches through normalized ghe dot com api url', function () {
        $this->privateKey->update([
            'private_key' => validGithubAppsApiPrivateKey(),
        ]);

        $githubApp = GithubApp::create([
            'name' => 'GHE App',
            'api_url' => 'https://api.octocorp.ghe.com',
            'html_url' => 'https://octocorp.ghe.com',
            'app_id' => 12345,
            'installation_id' => 67890,
            'client_id' => 'test-client-id',
            'client_secret' => 'test-client-secret',
            'webhook_secret' => 'test-webhook-secret',
            'private_key_id' => $this->privateKey->id,
            'team_id' => $this->team->id,
            'is_system_wide' => false,
            'is_public' => false,
        ]);

        // The GHE host is fictional, so resolve it to a public IP instead of hitting real DNS.
        Http::macro('GitSource', fn (string $url) => Http::withOptions(SafeExternalUrl::httpClientOptions(
            $url,
            resolver: fn (string $host): array => ['93.184.216.34'],
        )));

        Http::preventStrayRequests();
        Http::fake([
            'https://api.octocorp.ghe.com/app/installations/67890/access_tokens' => Http::response([
                'token' => 'installation-token',
            ]),
            'https://api.octocorp.ghe.com/installation/repositories*' => Http::response([
                'repositories' => [
                    ['name' => 'repo', 'full_name' => 'octocorp/repo'],
                ],
            ]),
            'https://api.octocorp.ghe.com/repos/octocorp/repo/branches' => Http::response([
                ['name' => 'main'],
            ]),
        ]);

        $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->getJson("/api/v1/github-apps/{$githubApp->id}/repositories")
            ->assertSuccessful()
            ->assertJsonPath('repositories.0.name', 'repo');

        $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->getJson("/api/v1/github-apps/{$githubApp->id}/repositories/octocorp/repo/branches")
            ->assertSuccessful()
            ->assertJsonPath('branches.0.name', 'main');

        Http::assertSent(fn ($request) => $request->url() === 'https://api.octocorp.ghe.com/installation/repositories?per_page=100&page=1');
        Http::assertSent(fn ($request) => $request->url() === 'https://api.octocorp.ghe.com/repos/octocorp/repo/branches');
    });
});

describe('GitHub app repositories and branches need access to team credentials', function () {
    beforeEach(function () {
        $this->githubApp = GithubApp::create([
            'name' => 'Private App',
            'api_url' => 'https://api.github.com',
            'html_url' => 'https://github.com',
            'app_id' => 12345,
            'installation_id' => 67890,
            'client_id' => 'test-client-id',
            'client_secret' => 'test-client-secret',
            'webhook_secret' => 'test-webhook-secret',
            'private_key_id' => $this->privateKey->id,
            'team_id' => $this->team->id,
            'is_system_wide' => false,
            'is_public' => false,
        ]);

        // Resolve api.github.com to a public IP instead of hitting real DNS.
        Http::macro('GitSource', fn (string $url) => Http::withOptions(SafeExternalUrl::httpClientOptions(
            $url,
            resolver: fn (string $host): array => ['93.184.216.34'],
        )));

        Http::preventStrayRequests();
        Http::fake([
            'https://api.github.com/app/installations/67890/access_tokens' => Http::response([
                'token' => 'installation-token',
            ]),
            'https://api.github.com/installation/repositories*' => Http::response([
                'repositories' => [
                    ['name' => 'repo', 'full_name' => 'octocorp/repo'],
                ],
            ]),
            'https://api.github.com/repos/octocorp/repo/branches' => Http::response([
                ['name' => 'main'],
            ]),
        ]);
    });

    test('a read-only member cannot load them with an API token', function (string $path) {
        $member = User::factory()->create();
        $this->team->members()->attach($member->id, ['role' => 'member']);
        $token = $member->createToken('member-read', ['read'], null, $this->team->id)->plainTextToken;

        $this->withToken($token)
            ->getJson("/api/v1/github-apps/{$this->githubApp->id}/{$path}")
            ->assertForbidden()
            ->assertJsonPath('message', 'You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages.');

        Http::assertNothingSent();
    })->with(['repositories', 'repositories/octocorp/repo/branches']);

    test('a read-only member cannot load them on the canvas of the team from the session of another team', function (string $path) {
        $member = User::factory()->create();
        $this->team->members()->attach($member->id, ['role' => 'member']);
        $ownTeam = Team::factory()->create();
        $ownTeam->members()->attach($member->id, ['role' => 'owner']);

        $this->actingAs($member)
            ->withSession(['currentTeam' => $ownTeam])
            ->withHeader('X-Canvas-Team', (string) $this->team->id)
            ->getJson("/canvas/api/github-apps/{$this->githubApp->id}/{$path}")
            ->assertForbidden();

        Http::assertNothingSent();
    })->with(['repositories', 'repositories/octocorp/repo/branches']);

    test('a member with write access on the whole team can load them with a read token', function (string $path, string $key, string $value) {
        $member = User::factory()->create();
        $this->team->members()->attach($member->id, [
            'role' => 'member',
            'access' => json_encode([['scope' => 'team', 'uuid' => null, 'levels' => ['write']]]),
        ]);
        $token = $member->createToken('member-read', ['read'], null, $this->team->id)->plainTextToken;

        $this->withToken($token)
            ->getJson("/api/v1/github-apps/{$this->githubApp->id}/{$path}")
            ->assertSuccessful()
            ->assertJsonPath($key, $value);
    })->with([
        ['repositories', 'repositories.0.full_name', 'octocorp/repo'],
        ['repositories/octocorp/repo/branches', 'branches.0.name', 'main'],
    ]);
});

test('the API answers 404 for an ID of a Git App that is not a number', function (string $method, string $path, string $message, string $id) {
    session(['currentTeam' => $this->team]);

    $this->withToken($this->user->createToken('root', ['root'])->plainTextToken)
        ->json($method, '/api/v1/'.sprintf($path, $id), ['name' => 'renamed'])
        ->assertNotFound()
        ->assertJsonPath('message', $message);
})->with([
    'GitHub update' => ['PATCH', 'github-apps/%s', 'GitHub app not found.'],
    'GitHub delete' => ['DELETE', 'github-apps/%s', 'GitHub app not found.'],
    'GitHub repositories' => ['GET', 'github-apps/%s/repositories', 'GitHub app not found.'],
    'GitHub branches' => ['GET', 'github-apps/%s/repositories/owner/repo/branches', 'GitHub app not found.'],
    'GitLab update' => ['PATCH', 'gitlab-apps/%s', 'GitLab app not found.'],
    'GitLab delete' => ['DELETE', 'gitlab-apps/%s', 'GitLab app not found.'],
])->with(['text' => 'abc', 'too large' => '99999999999999999999']);
