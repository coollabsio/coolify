<?php

use App\Livewire\Project\New\GithubPrivateRepository;
use App\Models\Application;
use App\Models\Environment;
use App\Models\GithubApp;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Inertia\Testing\AssertableInertia;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    config(['app.maintenance.store' => 'array']);
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0]));

    $this->team = Team::factory()->create(['show_boarding' => false]);
    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
    $this->memberWith = function (?array $access): User {
        $user = User::factory()->create();
        $this->team->members()->attach($user->id, ['role' => 'member', 'access' => $access === null ? null : json_encode($access)]);

        return $user;
    };
});

it('shows and stars a server only for a member with access to its whole team, also from a session in another team', function (bool $limited) {
    $member = ($this->memberWith)($limited ? [['scope' => 'project', 'uuid' => $this->project->uuid, 'levels' => ['write']]] : null);
    $ownTeam = Team::factory()->create(['show_boarding' => false]);
    $ownTeam->members()->attach($member->id, ['role' => 'owner']);
    $this->actingAs($member);
    session(['currentTeam' => $ownTeam]);

    $this->getJson("/servers/layout/{$this->server->uuid}/status")->assertStatus($limited ? 403 : 200);
    $this->postJson("/servers/layout/{$this->server->uuid}/star")->assertStatus($limited ? 403 : 200);

    expect($member->stars()->count())->toBe($limited ? 0 : 1);
})->with(['limited to a project' => true, 'the whole team' => false]);

it('lists the Git Apps of the team in the new application form only for a member who can use team credentials', function (array $grant, int $count) {
    GithubApp::create([
        'name' => 'team-app', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'custom_user' => 'git',
        'custom_port' => 22, 'app_id' => 1, 'installation_id' => 1, 'is_public' => false, 'team_id' => $this->team->id,
    ]);
    $this->actingAs(($this->memberWith)([$grant + ['uuid' => $this->project->uuid]]));
    session(['currentTeam' => $this->team]);

    // Write on a resource of the server lets the member place more resources there.
    $destination = $this->server->standaloneDockers()->firstOrFail();
    Application::factory()->create([
        'environment_id' => $this->environment->id, 'destination_id' => $destination->id, 'destination_type' => $destination->getMorphClass(),
    ]);
    $this->get("/project/{$this->project->uuid}/environment/{$this->environment->uuid}/new?".http_build_query([
        'ui' => 'svelte', 'type' => 'private-gh-app', 'server_id' => $this->server->id, 'destination' => $destination->uuid,
    ]))->assertOk()->assertInertia(fn (AssertableInertia $page) => $page->has('flow.apps', $count));
    Livewire::test(GithubPrivateRepository::class, ['type' => 'private-gh-app'])->assertCount('github_apps', $count);
})->with([
    'write on a project' => [['scope' => 'project', 'levels' => ['write']], 0],
    'write on the team' => [['scope' => 'team', 'levels' => ['write']], 1],
]);
