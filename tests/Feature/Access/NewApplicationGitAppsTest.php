<?php

use App\Livewire\Project\New\GiteaPrivateRepository;
use App\Livewire\Project\New\GithubPrivateRepository;
use App\Livewire\Project\New\GitlabPrivateRepository;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0]));
    $this->team = Team::factory()->create(['show_boarding' => false]);
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
});

it('lists the Git Apps of the team only for a member who can use team credentials', function (string $component, string $list, Closure $createApp, string $scope, int $count) {
    $createApp($this->team->id);
    $member = User::factory()->create();
    $this->team->members()->attach($member->id, ['role' => 'member', 'access' => json_encode([
        ['scope' => $scope, 'uuid' => $this->project->uuid, 'levels' => ['write']],
    ])]);
    $this->actingAs($member);
    session(['currentTeam' => $this->team]);

    Livewire::test($component, ['type' => 'private'])->assertCount($list, $count);
})->with([
    'GitHub' => [GithubPrivateRepository::class, 'github_apps', fn (int $teamId) => GithubApp::create([
        'name' => 'team-app', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'custom_user' => 'git',
        'custom_port' => 22, 'app_id' => 1, 'installation_id' => 1, 'is_public' => false, 'team_id' => $teamId,
    ])],
    'GitLab' => [GitlabPrivateRepository::class, 'gitlab_apps', fn (int $teamId) => GitlabApp::forceCreate([
        'name' => 'team-app', 'api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com',
        'access_token' => 'token', 'is_public' => false, 'team_id' => $teamId,
    ])],
    'Gitea' => [GiteaPrivateRepository::class, 'gitea_apps', fn (int $teamId) => GiteaApp::forceCreate([
        'name' => 'team-app', 'api_url' => 'https://gitea.com/api/v1', 'html_url' => 'https://gitea.com',
        'access_token' => 'token', 'is_public' => false, 'team_id' => $teamId,
    ])],
])->with([
    'write on a project' => ['project', 0],
    'write on the team' => ['team', 1],
]);
