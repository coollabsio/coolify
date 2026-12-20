<?php

use App\Livewire\Project\New\PublicGitRepository;
use App\Models\Application;
use App\Models\Environment;
use App\Models\GithubApp;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use App\Rules\SafeWebhookUrl;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Queue::fake();
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0]));
    Team::unguarded(fn () => Team::query()->firstOrCreate(['id' => 0], ['name' => 'Root Team', 'personal_team' => false]));
    // The same row as the production seeder: owned by the root team and not system-wide.
    GithubApp::unguarded(fn () => GithubApp::create([
        'id' => 0,
        'name' => 'Public GitHub',
        'api_url' => 'https://api.github.com',
        'html_url' => 'https://github.com',
        'is_public' => true,
        'team_id' => 0,
    ]));

    $this->team = Team::factory()->create();
    $user = User::factory()->create();
    $this->team->members()->attach($user->id, ['role' => 'owner']);
    $this->actingAs($user);
    session(['currentTeam' => $this->team]);

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
    $this->destination = StandaloneDocker::factory()->create(['server_id' => $server->id, 'name' => 'dest-public', 'network' => 'coolify-public']);

    SafeWebhookUrl::resolveHostsUsing(fn (): array => ['140.82.121.6']);
    Http::fake(['*' => Http::response(['name' => 'master'], 200, [
        'X-RateLimit-Remaining' => '50',
        'X-RateLimit-Reset' => (string) now()->addHour()->timestamp,
    ])]);
});

afterEach(function () {
    SafeWebhookUrl::resolveHostsUsing(null);
});

test('an owner of a team that is not the root team can create an application from a public GitHub repository', function () {
    Livewire::test(PublicGitRepository::class, ['type' => 'public'])
        ->set('parameters', ['project_uuid' => $this->project->uuid, 'environment_uuid' => $this->environment->uuid])
        ->set('query', ['destination' => $this->destination->uuid])
        ->set('repository_url', 'https://github.com/acme/web/tree/master')
        ->call('loadBranch')
        ->set('build_pack', 'dockerfile')
        ->call('submit')
        ->assertRedirect();

    $application = Application::query()->sole();

    expect($application->git_repository)->toBe('acme/web')
        ->and($application->git_branch)->toBe('master')
        ->and($application->source_type)->toBe(GithubApp::class)
        ->and($application->source_id)->toBe(0)
        ->and($application->environment_id)->toBe($this->environment->id);
});
