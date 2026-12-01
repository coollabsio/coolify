<?php

use App\Ai\Tools\CreateDatabase;
use App\Ai\Tools\CreateService;
use App\Models\Environment;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Laravel\Ai\Tools\Request;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Queue::fake();

    $this->rootTeam = Team::factory()->create(['id' => 0]);
    Server::factory()->create(['id' => 0, 'uuid' => 'localhost', 'team_id' => 0, 'ip' => 'host.docker.internal']);
    $this->project = Project::factory()->create(['team_id' => 0]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);

    // A root team member with team-wide write, who is not an instance admin.
    $this->operator = User::factory()->create();
    $this->rootTeam->members()->attach($this->operator->id, [
        'role' => 'member',
        'access' => json_encode([['scope' => 'team', 'uuid' => null, 'levels' => ['write', 'deploy', 'delete']]]),
    ]);
    $this->instanceAdmin = User::factory()->create();
    $this->rootTeam->members()->attach($this->instanceAdmin->id, ['role' => 'admin']);
});

afterEach(function () {
    Server::flushIdentityMap();
});

function localhostPlacementArgs(array $extra = []): array
{
    return [
        'project_uuid' => test()->project->uuid,
        'environment_uuid' => test()->environment->uuid,
        'server_uuid' => 'localhost',
        ...$extra,
    ];
}

function actAsRootTeamUser(User $user): void
{
    test()->actingAs($user);
    session(['currentTeam' => ['id' => 0]]);
}

test('create_database refuses a non-admin who places it on the server that runs Coolify', function () {
    actAsRootTeamUser($this->operator);

    $result = (string) (new CreateDatabase)->handle(new Request(localhostPlacementArgs(['type' => 'postgresql'])));

    expect($result)->toContain('Only an admin can place resources')
        ->and(StandalonePostgresql::count())->toBe(0);
});

test('create_service refuses a non-admin who places it on the server that runs Coolify', function () {
    actAsRootTeamUser($this->operator);

    $compose = base64_encode("services:\n  web:\n    image: nginx:alpine\n");
    $result = (string) (new CreateService)->handle(new Request(localhostPlacementArgs(['docker_compose_raw' => $compose])));

    expect($result)->toContain('Only an admin can place resources')
        ->and(Service::count())->toBe(0);
});

test('create_database lets an instance admin place it on the server that runs Coolify', function () {
    actAsRootTeamUser($this->instanceAdmin);

    $result = (string) (new CreateDatabase)->handle(new Request(localhostPlacementArgs(['type' => 'postgresql'])));

    expect($result)->toContain('Created postgresql database')
        ->and(StandalonePostgresql::count())->toBe(1);
});
