<?php

use App\Livewire\Source\Gitlab\Change;
use App\Models\Application;
use App\Models\Environment;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;
use App\Rules\SafeExternalUrl;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Illuminate\Testing\TestResponse;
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
        'redirect_uri' => 'https://coolify.example.com/webhooks/source/gitlab/redirect',
        'team_id' => $this->team->id,
        'is_system_wide' => false,
        'is_public' => false,
    ]);
});

function gitlabMainToken(int $expiresAt): array
{
    return ['access_token' => 'main-access', 'refresh_token' => 'main-refresh', 'expires_at' => $expiresAt];
}

function gitlabCloneToken(int $expiresAt): array
{
    return ['clone_access_token' => 'clone-access', 'clone_refresh_token' => 'clone-refresh', 'clone_expires_at' => $expiresAt];
}

function gitlabAuthorizationQuery(string $url): array
{
    expect($url)->toStartWith('https://gitlab.example.com/oauth/authorize?');
    parse_str(parse_url($url, PHP_URL_QUERY), $query);

    return $query;
}

function gitlabAuthorizationFromPage(GitlabApp $gitlabApp): array
{
    return gitlabAuthorizationQuery(Livewire::withQueryParams(['gitlab_app_uuid' => $gitlabApp->uuid])
        ->test(Change::class)
        ->instance()
        ->getOAuthUrl());
}

function gitlabCallback(string $state): TestResponse
{
    return test()->get('/webhooks/source/gitlab/redirect?'.http_build_query(['code' => 'code', 'state' => $state]));
}

function fakeGitlabTokens(array ...$tokens): void
{
    $sequence = Http::sequence();
    foreach ($tokens as [$name, $scope]) {
        $sequence->push(['access_token' => "{$name}-access", 'refresh_token' => "{$name}-refresh", 'expires_in' => 7200, 'scope' => $scope]);
    }
    Http::fake(['*/oauth/token' => $sequence]);
}

function gitlabServerCommands(GitlabApp $gitlabApp): string
{
    $application = Application::factory()->create([
        'environment_id' => Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $gitlabApp->team_id])->id])->id,
        'git_repository' => 'group/private-app',
        'git_branch' => 'main',
        'source_type' => GitlabApp::class,
        'source_id' => $gitlabApp->id,
    ]);

    return json_encode([
        $application->generateGitLsRemoteCommands('deployment', false),
        $application->generateGitImportCommands('deployment', exec_in_docker: false),
        $application->generateGitImportCommands('deployment', pull_request_id: 7, exec_in_docker: false),
    ]);
}

test('a new connection approves a read-only clone token and then a read-only api token', function () {
    fakeGitlabTokens(['clone', 'read_repository'], ['main', 'read_api']);

    $first = gitlabAuthorizationFromPage($this->gitlabApp);
    expect($first['scope'])->toBe('read_repository');

    $second = gitlabAuthorizationQuery(gitlabCallback($first['state'])->headers->get('Location'));
    expect($second['scope'])->toBe('read_api')
        ->and($second['client_id'])->toBe('client-id')
        ->and($second['redirect_uri'])->toBe('https://coolify.example.com/webhooks/source/gitlab/redirect')
        ->and($second['state'])->not->toBe($first['state'])
        ->and($this->gitlabApp->refresh()->isConnected())->toBeFalse();

    gitlabCallback($second['state'])->assertRedirect(route('source.gitlab.show', ['gitlab_app_uuid' => $this->gitlabApp->uuid]));

    expect($this->gitlabApp->refresh())
        ->access_token->toBe('main-access')
        ->refresh_token->toBe('main-refresh')
        ->clone_access_token->toBe('clone-access')
        ->clone_refresh_token->toBe('clone-refresh');
});

test('an answer of GitLab that is not JSON keeps the tokens and shows an error', function () {
    $this->gitlabApp->update([...gitlabMainToken(time() + 3600), ...gitlabCloneToken(time() + 3600)]);
    Http::fake(['*/oauth/token' => Http::response('<html>Maintenance</html>')]);

    gitlabCallback(gitlabAuthorizationFromPage($this->gitlabApp)['state'])
        ->assertRedirect(route('source.all'))
        ->assertSessionHas('error');

    expect($this->gitlabApp->refresh())
        ->access_token->toBe('main-access')
        ->clone_access_token->toBe('clone-access');
});

test('a connected source needs only the approval of the clone token', function () {
    $this->gitlabApp->update(gitlabMainToken(time() + 3600));
    fakeGitlabTokens(['clone', 'read_repository']);

    gitlabCallback(gitlabAuthorizationFromPage($this->gitlabApp)['state'])
        ->assertRedirect(route('source.gitlab.show', ['gitlab_app_uuid' => $this->gitlabApp->uuid]))
        ->assertSessionMissing('error');

    expect($this->gitlabApp->refresh())
        ->access_token->toBe('main-access')
        ->clone_access_token->toBe('clone-access');
});

test('a clone token with more than read access to repositories is refused', function (string $scope) {
    $this->gitlabApp->update(gitlabMainToken(time() + 3600));
    fakeGitlabTokens(['clone', $scope]);

    gitlabCallback(gitlabAuthorizationFromPage($this->gitlabApp)['state'])->assertSessionHas('error');

    expect($this->gitlabApp->refresh()->hasCloneToken())->toBeFalse();
})->with(['api', 'api read_repository', 'write_repository']);

test('servers get the clone token and never the main token', function () {
    $this->gitlabApp->update([...gitlabMainToken(time() + 3600), ...gitlabCloneToken(time() + 3600)]);

    expect(gitlabServerCommands($this->gitlabApp))
        ->toContain('oauth2:clone-access@')
        ->not->toContain('main-access');
});

test('a source from before the clone token continues to deploy', function () {
    $this->gitlabApp->update(gitlabMainToken(time() + 3600));

    expect(gitlabServerCommands($this->gitlabApp))->toContain('oauth2:main-access@');
});

test('an expired clone token is renewed without a change of the main token', function () {
    $this->gitlabApp->update([...gitlabMainToken(time() + 3600), ...gitlabCloneToken(time() - 10)]);
    fakeGitlabTokens(['renewed', 'read_repository']);

    expect(generateGitlabCloneToken($this->gitlabApp))->toBe('renewed-access');

    Http::assertSent(fn ($request) => $request['grant_type'] === 'refresh_token' && $request['refresh_token'] === 'clone-refresh');
    expect($this->gitlabApp->refresh())
        ->access_token->toBe('main-access')
        ->refresh_token->toBe('main-refresh')
        ->clone_refresh_token->toBe('renewed-refresh');
});

test('a clone token that GitLab does not renew is not replaced by the main token', function () {
    $this->gitlabApp->update([...gitlabMainToken(time() + 3600), ...gitlabCloneToken(time() - 10)]);
    Http::fake(['*/oauth/token' => Http::response(['error_description' => 'revoked'], 400)]);

    expect(fn () => generateGitlabCloneToken($this->gitlabApp))->toThrow(RuntimeException::class, 'revoked');
});

test('a reconnect replaces both tokens of a connected source', function () {
    $this->gitlabApp->update([...gitlabMainToken(time() + 3600), ...gitlabCloneToken(time() + 3600)]);
    fakeGitlabTokens(['new-clone', 'read_repository'], ['new-main', 'read_api']);

    $component = Livewire::withQueryParams(['gitlab_app_uuid' => $this->gitlabApp->uuid])
        ->test(Change::class)
        ->set('htmlUrl', 'https://unsaved.example.com')
        ->call('reconnect');
    $first = gitlabAuthorizationQuery($component->effects['redirect']);
    expect($first['scope'])->toBe('read_repository');

    $second = gitlabAuthorizationQuery(gitlabCallback($first['state'])->headers->get('Location'));
    expect($second['scope'])->toBe('read_api');

    gitlabCallback($second['state'])->assertRedirect(route('source.gitlab.show', ['gitlab_app_uuid' => $this->gitlabApp->uuid]));

    expect($this->gitlabApp->refresh())
        ->access_token->toBe('new-main-access')
        ->refresh_token->toBe('new-main-refresh')
        ->clone_access_token->toBe('new-clone-access')
        ->clone_refresh_token->toBe('new-clone-refresh');
});

test('a member cannot reconnect a source', function () {
    $this->gitlabApp->update(gitlabMainToken(time() + 3600));
    $member = User::factory()->create();
    $this->team->members()->attach($member->id, ['role' => 'member']);
    $this->actingAs($member);

    Livewire::withQueryParams(['gitlab_app_uuid' => $this->gitlabApp->uuid])
        ->test(Change::class)
        ->call('reconnect')
        ->assertNoRedirect()
        ->assertDispatched('error');
});
