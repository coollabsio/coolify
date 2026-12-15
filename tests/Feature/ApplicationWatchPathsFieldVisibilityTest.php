<?php

use App\Livewire\Project\Application\DeployTriggers;
use App\Livewire\Project\Application\General;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\GithubApp;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);

    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
    InstanceSettings::unguarded(function () {
        InstanceSettings::updateOrCreate(['id' => 0], []);
    });

    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $project->id]);
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->destination = StandaloneDocker::where('server_id', $server->id)->first()
        ?? StandaloneDocker::factory()->create(['server_id' => $server->id, 'network' => 'coolify-test']);
});

function watchPathsTestApplication(array $attributes): Application
{
    return Application::factory()->create([
        'environment_id' => test()->environment->id,
        'destination_id' => test()->destination->id,
        'destination_type' => StandaloneDocker::class,
        'git_repository' => 'git@github.com:acme/monorepo.git',
        ...$attributes,
    ]);
}

function watchPathsTestGithubApp(bool $isPublic): GithubApp
{
    return GithubApp::create([
        'name' => $isPublic ? 'public-github' : 'private-github-app',
        'team_id' => test()->team->id,
        'api_url' => 'https://api.github.com',
        'html_url' => 'https://github.com',
        'is_public' => $isPublic,
    ]);
}

/**
 * Regression for #12373: deploy-key applications have no source, but manual Git
 * webhooks still filter their deployments by watch paths.
 */
it('shows the watch paths field for deploy key applications', function (string $buildPack) {
    $privateKey = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $application = watchPathsTestApplication([
        'build_pack' => $buildPack,
        'private_key_id' => $privateKey->id,
    ]);

    Livewire::test(General::class, ['application' => $application->fresh()])
        ->assertSee('Watch paths');
})->with(['dockercompose', 'dockerfile', 'nixpacks']);

it('shows the watch paths field for private GitHub App applications', function () {
    $githubApp = watchPathsTestGithubApp(isPublic: false);
    $application = watchPathsTestApplication([
        'source_id' => $githubApp->id,
        'source_type' => GithubApp::class,
    ]);

    Livewire::test(General::class, ['application' => $application->fresh()])
        ->assertSee('Watch paths');
});

it('deploys a public repository application only for pushes that match the watch paths saved in deploy triggers', function (string $changedFile, bool $deploys) {
    Queue::fake();
    $this->destination->server->settings->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
    $githubApp = watchPathsTestGithubApp(isPublic: true);
    $application = watchPathsTestApplication([
        'git_repository' => 'https://github.com/acme/monorepo',
        'git_branch' => 'main',
        'source_id' => $githubApp->id,
        'source_type' => GithubApp::class,
    ]);

    Livewire::test(DeployTriggers::class, ['application' => $application->fresh()])
        ->set('triggerMode', 'watch_paths')
        ->call('setTriggerMode')
        ->set('watchPaths', 'src/**')
        ->call('saveWatchPaths')
        ->assertHasNoErrors();

    $body = json_encode([
        'ref' => 'refs/heads/main',
        'repository' => ['full_name' => 'acme/monorepo'],
        'before' => str_repeat('1', 40),
        'after' => str_repeat('2', 40),
        'commits' => [['id' => str_repeat('2', 40), 'message' => 'change', 'added' => [], 'removed' => [], 'modified' => [$changedFile]]],
    ], JSON_THROW_ON_ERROR);
    $this->call('POST', '/webhooks/source/github/events/manual', [], [], [], [
        'HTTP_X-GitHub-Event' => 'push',
        'HTTP_X-Hub-Signature-256' => 'sha256='.hash_hmac('sha256', $body, $application->refresh()->manual_webhook_secret_github),
        'REMOTE_ADDR' => '203.0.113.10',
        'CONTENT_TYPE' => 'application/json',
    ], $body)->assertOk();
    runPushedEvaluations();

    expect(ApplicationDeploymentQueue::query()->where('application_id', $application->id)->where('status', '!=', 'skipped')->exists())->toBe($deploys);
})->with([
    'matching file' => ['src/app.ts', true],
    'other file' => ['docs/readme.md', false],
]);

it('hides the watch paths field for applications without a Git repository', function () {
    $application = watchPathsTestApplication([
        'build_pack' => 'dockerfile',
        'dockerfile' => "FROM nginx:alpine\n",
    ]);

    Livewire::test(General::class, ['application' => $application->fresh()])
        ->assertDontSee('Watch paths');
});

it('keeps the watch paths that deploy triggers saved when the general settings are saved', function () {
    $application = watchPathsTestApplication(['build_pack' => 'nixpacks', 'watch_paths' => 'src/**']);
    $component = Livewire::test(General::class, ['application' => $application->fresh()]);
    $application->update(['watch_paths' => 'apps/web/**']);

    $component->call('submit')->assertHasNoErrors();

    expect($application->refresh()->watch_paths)->toBe('apps/web/**');
});
