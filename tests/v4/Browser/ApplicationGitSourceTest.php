<?php

use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\PrivateKey;
use App\Models\Server;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;

uses(RefreshDatabase::class);

beforeEach(fn () => Server::flushIdentityMap());

afterEach(fn () => Server::flushIdentityMap());

it('offers the previous Git source immediately after switching providers', function (int $status, string $message) {
    $stack = seedBrowserResourceStack(['instanceSettings' => ['disable_two_step_confirmation' => true]]);
    $gitea = GiteaApp::create([
        'team_id' => 0,
        'name' => 'Gitea source',
        'api_url' => 'https://gitea.example/api/v1',
        'html_url' => 'https://gitea.example',
        'access_token' => 'test-access',
        'refresh_token' => 'test-refresh',
    ]);
    openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $pem);
    $key = PrivateKey::create(['team_id' => 0, 'name' => 'App key', 'private_key' => $pem]);
    $github = GithubApp::create([
        'team_id' => 0,
        'name' => 'GitHub source',
        'api_url' => 'https://api.github.com',
        'html_url' => 'https://github.com',
        'app_id' => 12,
        'installation_id' => 34,
        'private_key_id' => $key->id,
        'is_public' => false,
    ]);
    Http::fake([
        'https://api.github.com/app/installations/*' => Http::response(['token' => 'test-token'], 201),
        'https://api.github.com/repos/*' => Http::response($status === 200 ? ['id' => 123] : ['message' => 'Unavailable'], $status),
    ]);
    $application = createBrowserApplication($stack, [
        'source_id' => $gitea->id,
        'source_type' => GiteaApp::class,
        'git_repository' => 'acme/demo',
    ]);
    loginAndSkipBoarding();

    $page = visit(applicationConfigurationUrl($stack['project'], $stack['environment'], $application).'/source');
    $page->click('button:visible:has-text("GitHub source")')
        ->click('button:visible:has-text("Confirm")')
        ->assertSee($message)
        ->assertSeeIn('[aria-current=true]', 'GitHub source')
        ->assertCount('button:visible:has-text("Gitea source")', 1)
        ->assertCount('button:visible:has-text("GitHub source")', 0)
        ->screenshot(filename: "application-git-source-$status");

    expect($application->fresh()->source->is($github))->toBeTrue();
})->with([
    'repository found' => [200, 'Source updated!'],
    'repository unavailable' => [404, 'GitHub API call failed'],
]);
