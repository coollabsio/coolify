<?php

use App\Livewire\Project\Shared\ResourceOperations;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    config(['cache.default' => 'array', 'app.maintenance.store' => 'array']);
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0]));
    Server::flushIdentityMap();
    Cache::flush();

    $this->team = Team::factory()->create(['show_boarding' => false]);
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->destination = $server->standaloneDockers()->firstOrFail();

    $this->shop = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'shop']);
    $shopProduction = Environment::factory()->create(['project_id' => $this->shop->id, 'name' => 'prod']);
    $this->blog = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'blog']);
    $blogStaging = Environment::factory()->create(['project_id' => $this->blog->id, 'name' => 'staging']);

    $this->shopApi = afterSwitchApplication($shopProduction, $this->destination);
    $this->blogWeb = afterSwitchApplication($blogStaging, $this->destination);

    $this->ownTeam = Team::factory()->create(['show_boarding' => false]);
});

function afterSwitchApplication(Environment $environment, $destination): Application
{
    return Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
}

function afterSwitchUser(Team $team, string $role, ?array $access, Team $ownTeam): User
{
    $user = User::factory()->create();
    $user->teams()->attach($team, ['role' => $role, 'access' => $access === null ? null : json_encode($access)]);
    $user->teams()->attach($ownTeam, ['role' => 'owner']);
    test()->actingAs($user);
    session(['currentTeam' => $ownTeam]);

    return $user;
}

it('lists only granted projects of a team on a resource page after the session switches to another team', function () {
    afterSwitchUser($this->team, 'member', [['scope' => 'resource', 'uuid' => $this->shopApi->uuid, 'levels' => ['read']]], $this->ownTeam);

    $operations = Livewire::test(ResourceOperations::class, ['resource' => $this->shopApi]);

    expect($operations->get('projects')->pluck('name')->all())->toBe(['shop'])
        ->and($operations->get('projects')->first()->environments->pluck('name')->all())->toBe(['prod'])
        ->and($this->blog->environments()->count())->toBe(0)
        ->and(Application::query()->whereKey($this->blogWeb->id)->exists())->toBeFalse();
});

it('keeps every row of a team for a user who is an admin or a team-wide member there', function (string $role, ?array $access) {
    afterSwitchUser($this->team, $role, $access, $this->ownTeam);

    expect(Project::query()->where('team_id', $this->team->id)->orderBy('name')->pluck('name')->all())->toBe(['blog', 'shop'])
        ->and(Application::query()->count())->toBe(2);
})->with([
    'admin with stored grants' => ['admin', [['scope' => 'resource', 'uuid' => 'not-used', 'levels' => ['read']]]],
    'member without stored grants' => ['member', null],
    'member with a team grant' => ['member', [['scope' => 'team', 'uuid' => null, 'levels' => ['read']]]],
]);

it('keeps the instance database for an instance admin with resource grants in another team', function () {
    $rootTeam = Team::factory()->create(['id' => 0]);
    afterSwitchUser($this->team, 'member', [['scope' => 'resource', 'uuid' => $this->blogWeb->uuid, 'levels' => ['read']]], $rootTeam);
    StandalonePostgresql::forceCreate([
        'id' => 0, 'name' => 'coolify-db', 'postgres_password' => 'password', 'image' => 'postgres:17',
        'destination_id' => $this->destination->id, 'destination_type' => $this->destination->getMorphClass(),
    ]);

    expect(StandalonePostgresql::query()->find(0))->not->toBeNull()
        ->and(Application::query()->pluck('id')->all())->toBe([$this->blogWeb->id]);
});
