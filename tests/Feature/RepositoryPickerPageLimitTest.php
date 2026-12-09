<?php

use App\Livewire\Project\New\GithubPrivateRepository;
use App\Livewire\Project\New\GitlabPrivateRepository;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\Http;
use Livewire\Livewire;

uses(RefreshDatabase::class);

/**
 * Http::GitSource() pins DNS before Http::fake() answers, so use a public IP
 * literal that needs no DNS lookup. No request leaves the test.
 */
const PICKER_PAGE_LIMIT_GIT_HOST = 'https://1.1.1.1';

/**
 * A picker without a page limit never returns, so the fake git host fails the request here.
 */
const PICKER_PAGE_LIMIT_CUTOFF = 300;

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);

    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
});

/**
 * Answer every page of the git host with the given callback and count the pages that were requested.
 *
 * @param  Closure(string, int): mixed  $answer  gets the request path and the page number
 */
function fakeGitHostForPickerPageLimit(Closure $answer): object
{
    $pages = new stdClass;
    $pages->count = 0;

    Http::fake(function (Request $request) use ($pages, $answer) {
        $path = parse_url($request->url(), PHP_URL_PATH);
        if (str_ends_with($path, '/access_tokens')) {
            return Http::response(['token' => 'fake-installation-token'], 201);
        }
        $pages->count++;
        if ($pages->count >= PICKER_PAGE_LIMIT_CUTOFF) {
            return Http::response(['message' => 'The picker follows the pages of the git host without a limit.'], 404);
        }

        return Http::response($answer($path, (int) data_get($request->data(), 'page', 1)));
    });

    return $pages;
}

function pickerPageLimitGithubApp(Team $team): GithubApp
{
    openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]), $pemKey);

    return GithubApp::create([
        'name' => 'Self-hosted GitHub',
        'api_url' => PICKER_PAGE_LIMIT_GIT_HOST,
        'html_url' => PICKER_PAGE_LIMIT_GIT_HOST,
        'custom_user' => 'git',
        'custom_port' => 22,
        'app_id' => 12345,
        'installation_id' => 67890,
        'client_id' => 'test-client-id',
        'client_secret' => 'test-client-secret',
        'webhook_secret' => 'test-webhook-secret',
        'private_key_id' => PrivateKey::create(['name' => 'Test Key', 'private_key' => $pemKey, 'team_id' => $team->id])->id,
        'team_id' => $team->id,
        'is_system_wide' => false,
    ]);
}

describe('GitHub repository picker', function () {
    test('loadRepositories stops at an empty page when the host reports a total that no page reaches', function () {
        $pages = fakeGitHostForPickerPageLimit(fn () => ['total_count' => 1_000_000_000, 'repositories' => []]);

        Livewire::test(GithubPrivateRepository::class, ['type' => 'private-gh-app'])
            ->call('loadRepositories', pickerPageLimitGithubApp($this->team)->id)
            ->assertNotDispatched('error')
            ->assertSet('current_step', 'repository');

        expect($pages->count)->toBe(2);
    });

    test('loadRepositories stops at the page limit when the host never reaches its total', function () {
        $pages = fakeGitHostForPickerPageLimit(fn () => [
            'total_count' => 1_000_000_000,
            'repositories' => [['id' => 1, 'name' => 'repo', 'owner' => ['login' => 'org']]],
        ]);

        Livewire::test(GithubPrivateRepository::class, ['type' => 'private-gh-app'])
            ->call('loadRepositories', pickerPageLimitGithubApp($this->team)->id)
            ->assertNotDispatched('error')
            ->assertSet('current_step', 'repository');

        expect($pages->count)->toBe(100);
    });

    test('loadBranches stops at the page limit when every page is full', function () {
        $pages = fakeGitHostForPickerPageLimit(fn (string $path) => str_ends_with($path, '/installation/repositories')
            ? ['total_count' => 1, 'repositories' => [['id' => 1, 'name' => 'repo', 'owner' => ['login' => 'org']]]]
            : array_fill(0, 100, ['name' => 'branch']));

        $picker = Livewire::test(GithubPrivateRepository::class, ['type' => 'private-gh-app'])
            ->call('loadRepositories', pickerPageLimitGithubApp($this->team)->id);
        $pages->count = 0;
        $picker->call('loadBranches')
            ->assertSet('selected_branch_name', 'branch');

        expect($pages->count)->toBe(100);
    });

    test('loadRepositories and loadBranches still load every page of an honest host', function () {
        $pages = fakeGitHostForPickerPageLimit(function (string $path, int $page) {
            $ids = collect(range(1, 250))->forPage($page, 100)->values();

            return str_ends_with($path, '/installation/repositories')
                ? ['total_count' => 250, 'repositories' => $ids->map(fn (int $id) => ['id' => $id, 'name' => "repo-{$id}", 'owner' => ['login' => 'org']])->all()]
                : $ids->map(fn (int $id) => ['name' => "branch-{$id}"])->all();
        });

        Livewire::test(GithubPrivateRepository::class, ['type' => 'private-gh-app'])
            ->call('loadRepositories', pickerPageLimitGithubApp($this->team)->id)
            ->assertCount('repositories', 250)
            ->call('loadBranches')
            ->assertCount('branches', 250);

        expect($pages->count)->toBe(6);
    });
});

describe('GitLab repository picker', function () {
    test('loadBranches stops at the page limit when every page is full', function () {
        $gitlabApp = GitlabApp::create([
            'name' => 'Self-hosted GitLab',
            'api_url' => PICKER_PAGE_LIMIT_GIT_HOST.'/api/v4',
            'html_url' => PICKER_PAGE_LIMIT_GIT_HOST,
            'custom_user' => 'git',
            'custom_port' => 22,
            'client_id' => 'client-id',
            'client_secret' => 'client-secret',
            'webhook_token' => 'secret-webhook-token',
            'access_token' => 'access-token',
            'refresh_token' => 'refresh-token',
            'expires_at' => time() + 3600,
            'team_id' => $this->team->id,
            'is_system_wide' => false,
            'is_public' => false,
        ]);
        $pages = fakeGitHostForPickerPageLimit(fn (string $path) => str_ends_with($path, '/projects')
            ? [['id' => 1, 'name' => 'repo', 'path_with_namespace' => 'group/repo']]
            : array_fill(0, 100, ['name' => 'branch']));

        $picker = Livewire::test(GitlabPrivateRepository::class, ['type' => 'private-gitlab-app'])
            ->call('loadRepositories', $gitlabApp->id);
        $pages->count = 0;
        $picker->call('loadBranches')
            ->assertNotDispatched('error')
            ->assertSet('selected_branch_name', 'branch');

        expect($pages->count)->toBe(50);
    });
});
