<?php

use App\Livewire\Project\Shared\ConfigurationChecker;
use App\Livewire\Source\Gitea\Change as GiteaChange;
use App\Livewire\Source\Gitlab\Change as GitlabChange;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\GiteaApp;
use App\Models\GitlabApp;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Inertia\Testing\AssertableInertia;
/*
 * A repository address can hold credentials (https://user:token@host/repo). The Svelte UI shows them only to users
 * who can read the secrets of the application.
 */
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->fx = projectConfigFixture();
    config()->set('app.maintenance.store', 'array');
    config()->set('ui.stack', 'svelte');
    $this->withoutVite();
    Http::fake();
    $this->application = Application::factory()->create([
        'name' => 'shop', 'ports_exposes' => '3000', 'status' => 'running:healthy',
        'git_repository' => 'https://ci:old-canary@git.example.com/acme/shop', 'git_branch' => 'main',
        'environment_id' => $this->fx['environment']->id,
        'destination_id' => $this->fx['destination']->id, 'destination_type' => $this->fx['destination']->getMorphClass(),
    ])->fresh();
    $this->member = User::factory()->create();
    $this->fx['team']->members()->attach($this->member->id, ['role' => 'member']);
    $this->actingAs($this->fx['user']);
});

/** @return array<string, mixed> */
function changedRepositoryOfLayoutStatus(Application $application): array
{
    $response = test()->getJson("/resources/layout/application/{$application->uuid}/status")->assertOk();

    return collect($response->json('checker.diff.changes'))->firstWhere('key', 'source.git_repository');
}

it('shows the change of a repository address without its value to a member', function () {
    $deployment = ApplicationDeploymentQueue::create([
        'application_id' => (string) $this->application->id, 'deployment_uuid' => 'redaction-deployment', 'status' => 'finished', 'commit' => 'HEAD',
    ]);
    $this->application->markDeploymentConfigurationApplied($deployment);
    $this->application->update(['git_repository' => 'https://ci:new-canary@git.example.com/acme/shop']);

    expect(json_encode(changedRepositoryOfLayoutStatus($this->application)))->toContain('old-canary', 'new-canary');

    $this->actingAs($this->member);
    $change = changedRepositoryOfLayoutStatus($this->application);
    expect(json_encode($change))->not->toContain('canary')
        ->and($change)->toMatchArray(['old_display_value' => '••••••••', 'new_display_value' => '••••••••', 'display_summary' => 'Changed']);
});

it('lists the resources of a Git app with a repository address without its credentials', function (string $kind, string $model) {
    $source = $model::create([
        'name' => 'Git app', 'api_url' => 'https://git.example.com', 'html_url' => 'https://git.example.com',
        'team_id' => $this->fx['team']->id, 'is_public' => false, 'is_system_wide' => false,
    ]);
    $this->application->forceFill(['source_id' => $source->id, 'source_type' => $model])->saveQuietly();

    $this->actingAs($this->member);
    session(['currentTeam' => $this->fx['team']]);
    $this->get("/source/{$kind}/{$source->uuid}")->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page
            ->where('applications.0.name', 'shop')
            ->where('applications.0.repository', 'https://git.example.com/acme/shop:main'));
})->with([
    'GitLab' => ['gitlab', GitlabApp::class],
    'Gitea' => ['gitea', GiteaApp::class],
]);

it('lists the resources of a Git app in Livewire with a repository address without its credentials', function (string $component, string $model, string $parameter) {
    $source = $model::create([
        'name' => 'Git app', 'api_url' => 'https://git.example.com', 'html_url' => 'https://git.example.com',
        'team_id' => $this->fx['team']->id, 'is_public' => false, 'is_system_wide' => false,
    ]);
    $this->application->forceFill(['source_id' => $source->id, 'source_type' => $model])->saveQuietly();
    $source->forceFill(['access_token' => 'access', 'refresh_token' => 'refresh'])->saveQuietly();

    $this->actingAs($this->member);
    session(['currentTeam' => $this->fx['team']]);
    Livewire::test($component, [$parameter => $source->uuid])
        ->assertSee('https://git.example.com/acme/shop:main')
        ->assertDontSee('canary');
})->with([
    'GitLab' => [GitlabChange::class, GitlabApp::class, 'gitlab_app_uuid'],
    'Gitea' => [GiteaChange::class, GiteaApp::class, 'gitea_app_uuid'],
]);

it('shows the change of a repository address in Livewire without its value to a member', function () {
    $deployment = ApplicationDeploymentQueue::create([
        'application_id' => (string) $this->application->id, 'deployment_uuid' => 'redaction-livewire', 'status' => 'finished', 'commit' => 'HEAD',
    ]);
    $this->application->markDeploymentConfigurationApplied($deployment);
    $this->application->update(['git_repository' => 'https://ci:new-canary@git.example.com/acme/shop']);

    $this->actingAs($this->member);
    session(['currentTeam' => $this->fx['team']]);
    $component = Livewire::test(ConfigurationChecker::class, ['resource' => $this->application->refresh()]);

    expect($component->get('isConfigurationChanged'))->toBeTrue()
        ->and(json_encode($component->snapshot).$component->html())->not->toContain('canary');
});

it('gives MCP clients with a read token a repository address without its credentials', function (string $method, array $params) {
    instanceSettings()->update(['is_mcp_server_enabled' => true]);
    session(['currentTeam' => $this->fx['team']]);
    $token = $this->fx['user']->createToken('mcp-read', ['read'])->plainTextToken;
    app('auth')->forgetGuards();

    $response = $this->withToken($token)->postJson('/mcp', [
        'jsonrpc' => '2.0', 'id' => 1, 'method' => $method, 'params' => str_replace('{uuid}', $this->application->uuid, $params),
    ], ['Accept' => 'application/json, text/event-stream'])->assertOk();

    expect(stripslashes(stripslashes($response->getContent())))
        ->toContain('git.example.com/acme/shop')
        ->not->toContain('canary');
})->with([
    'list_applications' => ['tools/call', ['name' => 'list_applications']],
    'application resource' => ['resources/read', ['uri' => 'coolify://application/{uuid}']],
]);
