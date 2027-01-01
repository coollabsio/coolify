<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\GiteaApp;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Inertia\Testing\AssertableInertia;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate([
        'id' => 0,
        'fqdn' => null,
        'public_ipv4' => null,
        'public_ipv6' => null,
    ]);

    $this->team = Team::factory()->create(['show_boarding' => false]);
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);

    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
    $this->withoutVite();
});

test('the source page of the Svelte interface shows repository addresses without credentials', function (string $provider) {
    /** @var array{model: class-string<GitlabApp|GiteaApp>, route: string, param: string} $case */
    $case = match ($provider) {
        'gitlab' => ['model' => GitlabApp::class, 'route' => 'source.gitlab.show', 'param' => 'gitlab_app_uuid'],
        'gitea' => ['model' => GiteaApp::class, 'route' => 'source.gitea.show', 'param' => 'gitea_app_uuid'],
    };

    $source = $case['model']::create([
        'name' => "Test {$provider}",
        'api_url' => 'https://git.example.com/api',
        'html_url' => 'https://git.example.com',
        'organization' => 'acme',
        'team_id' => $this->team->id,
        'is_system_wide' => false,
        'is_public' => false,
    ]);

    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);

    Application::factory()->create([
        'environment_id' => $environment->id,
        'name' => 'HTTP app',
        'git_repository' => 'https://alice:s3cr3t-pass@git.example.com/acme/shop.git',
        'git_branch' => 'main',
        'source_id' => $source->id,
        'source_type' => $source::class,
    ]);
    Application::factory()->create([
        'environment_id' => $environment->id,
        'name' => 'SSH app',
        'git_repository' => 'git@git.example.com:acme/shop.git',
        'git_branch' => 'main',
        'source_id' => $source->id,
        'source_type' => $source::class,
    ]);

    $response = $this->get(route($case['route'], [$case['param'] => $source->uuid]).'?ui=svelte');

    $response->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->component('Source/GitOAuth')
        ->where('applications.0.name', 'HTTP app')
        ->where('applications.0.repository', 'https://git.example.com/acme/shop.git:main')
        ->where('applications.1.name', 'SSH app')
        ->where('applications.1.repository', 'git@git.example.com:acme/shop.git:main'));

    $response->assertDontSee('alice:s3cr3t-pass');
    expect($response->getContent())->not->toContain('s3cr3t-pass');
})->with(['gitlab', 'gitea']);
