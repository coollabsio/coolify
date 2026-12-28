<?php

use App\Livewire\Source\Gitlab\Change;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use App\Rules\SafeExternalUrl;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Http::macro('GitSource', fn (string $url) => Http::withOptions(SafeExternalUrl::httpClientOptions(
        $url,
        resolver: fn (string $host): array => ['93.184.216.34'],
    )));

    InstanceSettings::forceCreate(['id' => 0]);
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);

    $this->gitlabApp = GitlabApp::create([
        'name' => 'Self-hosted GitLab',
        'api_url' => 'https://gitlab.example.com/api/v4',
        'html_url' => 'https://gitlab.example.com',
        'custom_user' => 'git',
        'custom_port' => 22,
        'client_id' => 'client-id',
        'client_secret' => 'client-secret',
        'access_token' => 'old-access-token',
        'refresh_token' => 'old-refresh-token',
        'expires_at' => time() - 10,
        'team_id' => $this->team->id,
        'is_system_wide' => false,
        'is_public' => false,
    ]);
});

test('the authorization asks GitLab only for read scopes', function () {
    $url = Livewire::withQueryParams(['gitlab_app_uuid' => $this->gitlabApp->uuid])
        ->test(Change::class)
        ->instance()
        ->getOAuthUrl();

    parse_str(parse_url($url, PHP_URL_QUERY), $query);

    expect(explode(' ', $query['scope']))->toEqualCanonicalizing(['read_api', 'read_repository']);
});

test('a connection needs a new authorization unless its scopes are read-only', function (?string $scope, bool $expected) {
    $this->gitlabApp->update(['oauth_scope' => $scope]);

    expect($this->gitlabApp->refresh()->needsReadOnlyReconnect())->toBe($expected);
})->with([
    'connected before scopes were stored' => [null, true],
    'full api' => ['api read_user read_repository', true],
    'repository write' => ['read_api write_repository', true],
    'read-only' => ['read_api read_repository', false],
    'read-only in another order' => ['read_repository read_api', false],
]);

test('a source that is not connected needs no new authorization', function () {
    $this->gitlabApp->update(['access_token' => null, 'refresh_token' => null]);

    expect($this->gitlabApp->refresh()->needsReadOnlyReconnect())->toBeFalse();
});

test('a token refresh stores the scopes that GitLab returns', function (array $extra, string $expected) {
    $this->gitlabApp->update(['oauth_scope' => 'read_api read_repository']);
    Http::fake(['*/oauth/token' => Http::response([
        'access_token' => 'new-access-token',
        'refresh_token' => 'new-refresh-token',
        'expires_in' => 7200,
        ...$extra,
    ])]);

    refreshGitlabToken($this->gitlabApp);

    expect($this->gitlabApp->refresh())
        ->access_token->toBe('new-access-token')
        ->oauth_scope->toBe($expected);
})->with([
    'scope in the response' => [['scope' => 'api read_repository'], 'api read_repository'],
    'no scope in the response' => [[], 'read_api read_repository'],
]);
