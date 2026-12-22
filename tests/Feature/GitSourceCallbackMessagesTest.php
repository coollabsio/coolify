<?php

use App\Http\Middleware\HandleInertiaRequests;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;
use App\Rules\SafeExternalUrl;
use App\Support\GitSourceSetupState;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Illuminate\Testing\TestResponse;

uses(RefreshDatabase::class);

/*
 * The callbacks of the Git providers redirect with an `error` or `success` message in the session. The page that
 * opens shows it as a toast, in the Livewire and in the Svelte UI. Both toasts render HTML, and a message can
 * hold text of the remote server, so the page gets it escaped.
 */

const REMOTE_OAUTH_ERROR = '<a href="https://evil.example">Sign in again</a>';
const ESCAPED_REMOTE_OAUTH_ERROR = '&lt;a href=&quot;https://evil.example&quot;&gt;Sign in again&lt;/a&gt;';

beforeEach(function () {
    Http::macro('GitSource', fn (string $url) => Http::withOptions(SafeExternalUrl::httpClientOptions(
        $url,
        resolver: fn (string $host): array => ['93.184.216.34'],
    )));
    InstanceSettings::forceCreate(['id' => 0]);

    $this->team = Team::factory()->create(['show_boarding' => false]);
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
});

function createOAuthSource(string $provider): GitlabApp|GiteaApp
{
    $attributes = [
        'name' => 'Self-hosted source',
        'api_url' => "https://{$provider}.example.com/api",
        'html_url' => "https://{$provider}.example.com",
        'client_id' => 'client-id',
        'client_secret' => 'client-secret',
        'redirect_uri' => "https://coolify.example.com/webhooks/source/{$provider}/redirect",
        'team_id' => test()->team->id,
        'is_system_wide' => false,
        'is_public' => false,
    ];

    return $provider === 'gitlab' ? GitlabApp::create($attributes) : GiteaApp::create($attributes);
}

/** The page of the given UI, as the browser loads it after the redirect of a callback. */
function openSourcePage(string $url, string $ui): TestResponse
{
    if ($ui === 'livewire') {
        return test()->get($url.'?ui=livewire');
    }

    return test()->withHeaders([
        'X-Inertia' => 'true',
        'X-Inertia-Version' => (string) app(HandleInertiaRequests::class)->version(request()),
    ])->get($url.'?ui=svelte');
}

/**
 * The messages that the page shows as toasts, by type.
 *
 * @return array<string, string>
 */
function toastsOfSourcePage(TestResponse $response, string $ui): array
{
    if ($ui === 'svelte') {
        return collect($response->json('flash.toasts') ?? [])->pluck('description', 'type')->all();
    }

    // The Livewire page dispatches the `error` / `success` event of the toast with the message as a JS string.
    preg_match_all('/\$wire\.dispatch\(\'(error|success)\', \'(.*?)\'\)"/', $response->getContent(), $matches, PREG_SET_ORDER);

    return collect($matches)->mapWithKeys(fn (array $match): array => [$match[1] => json_decode('"'.$match[2].'"')])->all();
}

test('the source page shows the escaped error of a failed OAuth token exchange', function (string $provider, string $ui) {
    $source = createOAuthSource($provider);
    Http::fake(['*' => Http::response(['error_description' => REMOTE_OAUTH_ERROR], 400)]);
    $stateKey = $provider === 'gitlab' ? GitSourceSetupState::gitlabStateKey('state') : GitSourceSetupState::giteaStateKey('state');
    Cache::put($stateKey, ["{$provider}_app_id" => $source->id, 'team_id' => $this->team->id, 'user_id' => $this->user->id], now()->addMinutes(60));
    $page = route("source.{$provider}.show", ["{$provider}_app_uuid" => $source->uuid], absolute: false);

    $this->get("/webhooks/source/{$provider}/redirect?code=any&state=state")->assertRedirect($page);

    $name = $provider === 'gitlab' ? 'GitLab' : 'Gitea';
    expect(toastsOfSourcePage(openSourcePage($page, $ui)->assertOk(), $ui))
        ->toBe(['error' => "{$name} OAuth failed: ".ESCAPED_REMOTE_OAUTH_ERROR]);
})->with(['gitlab', 'gitea'])->with(['livewire', 'svelte']);

test('the sources list shows the error of a refused OAuth callback', function (string $provider, string $ui) {
    Http::fake();

    $this->get("/webhooks/source/{$provider}/redirect?code=any&state=unknown")->assertRedirect(route('source.all'));

    $name = $provider === 'gitlab' ? 'GitLab' : 'Gitea';
    expect(toastsOfSourcePage(openSourcePage('/sources', $ui)->assertOk(), $ui))
        ->toBe(['error' => "Invalid or expired {$name} OAuth state. Please start the authorization again."]);
})->with(['gitlab', 'gitea'])->with(['livewire', 'svelte']);

test('a page without a callback message shows no toast', function (string $ui) {
    expect(toastsOfSourcePage(openSourcePage('/sources', $ui)->assertOk(), $ui))->toBe([]);
})->with(['livewire', 'svelte']);

function createGithubAppForMessages(): GithubApp
{
    return GithubApp::create([
        'uuid' => (string) str()->uuid(),
        'name' => 'Message Test App',
        'api_url' => 'https://api.github.com',
        'html_url' => 'https://github.com',
        'custom_user' => 'git',
        'custom_port' => 22,
        'team_id' => test()->team->id,
        'app_id' => 12345,
        'installation_id' => 67890,
        'client_id' => 'client',
        'client_secret' => 'secret',
        'webhook_secret' => 'webhook',
    ]);
}

test('the GitHub App page shows the escaped message of the GitHub callback', function (string $ui, string $type) {
    $githubApp = createGithubAppForMessages();

    $this->withSession([$type => 'Installation <b>failed</b>']);
    $response = openSourcePage("/source/github/{$githubApp->uuid}", $ui);

    expect(toastsOfSourcePage($response->assertOk(), $ui))->toBe([$type => 'Installation &lt;b&gt;failed&lt;/b&gt;']);
})->with(['livewire', 'svelte'])->with(['error', 'success']);

test('the Svelte GitHub App page keeps the message when it redirects back to the resource creation', function () {
    $githubApp = createGithubAppForMessages();
    $from = ['source_id' => $githubApp->id, 'back' => 'project.resource.create', 'parameters' => ['project_uuid' => 'project', 'environment_uuid' => 'environment']];

    $this->withSession(['error' => 'GitHub App installation could not be verified: <b>reason</b>', 'from' => $from]);
    $response = openSourcePage("/source/github/{$githubApp->uuid}", 'svelte');

    $response->assertRedirect()->assertInertiaFlash('toasts.0', [
        'type' => 'error',
        'title' => 'Error',
        'description' => 'GitHub App installation could not be verified: &lt;b&gt;reason&lt;/b&gt;',
    ]);
});

test('the Livewire GitHub App page keeps the message when it redirects back to the resource creation', function () {
    $githubApp = createGithubAppForMessages();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = $project->environments()->first();
    $from = ['source_id' => $githubApp->id, 'back' => 'project.resource.create', 'parameters' => ['project_uuid' => $project->uuid, 'environment_uuid' => $environment->uuid]];

    // As the redirect of the callback leaves it: a flashed message that lives for this request only.
    $this->withSession(['error' => 'Verification failed: <b>reason</b>', '_flash' => ['old' => ['error'], 'new' => []], 'from' => $from]);
    $redirect = openSourcePage("/source/github/{$githubApp->uuid}", 'livewire')->assertRedirect();
    $page = openSourcePage(parse_url($redirect->headers->get('Location'), PHP_URL_PATH), 'livewire')->assertOk();

    expect(toastsOfSourcePage($page, 'livewire'))->toBe(['error' => 'Verification failed: &lt;b&gt;reason&lt;/b&gt;']);
});
