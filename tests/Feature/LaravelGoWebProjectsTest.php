<?php

use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Once;

it('keeps Svelte project totals and hosts within the session grants when Go reads the data', function () {
    $db = DB::connection()->getConfig();
    expect($db['driver'])->toBe('pgsql')->and($db['database'])->toBe('coolify_testing');
    $schema = 'laravel_go_'.bin2hex(random_bytes(8));
    DB::statement("CREATE SCHEMA $schema");
    $this->beforeApplicationDestroyed(fn () => DB::statement("DROP SCHEMA $schema CASCADE"));
    config([
        'database.connections.pgsql.search_path' => $schema,
        'app.maintenance.store' => 'array',
        'ui.stack' => 'svelte',
        'constants.coolify.self_hosted' => true,
    ]);
    DB::purge('pgsql');
    expect(DB::scalar('SELECT current_schema()'))->toBe($schema);
    $this->artisan('migrate', ['--force' => true])->assertSuccessful();
    $this->withoutVite();
    InstanceSettings::forceCreate(['id' => 0]);
    $team = Team::factory()->create(['id' => 0, 'show_boarding' => false]);
    $other = Team::factory()->create(['show_boarding' => false]);
    $owner = User::factory()->create();
    $owner->teams()->attach($team, ['role' => 'owner']);
    $member = User::factory()->create();
    $member->teams()->attach($other, ['role' => 'owner']);
    Project::factory()->create(['team_id' => $other->id, 'name' => 'Foreign']);
    Project::factory()->create(['team_id' => 0, 'name' => 'Empty']);
    $project = Project::factory()->create(['team_id' => 0, 'name' => 'Bookshop']);
    $environment = $project->environments()->sole();
    $server = fn ($name) => Server::factory()->create(['team_id' => 0, 'name' => $name]);
    $main = $server('Node 10');
    $replica = $server('Node 2');
    $hidden = $server('Internal');
    $app = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_type' => $main->standaloneDockers()->firstOrFail()->getMorphClass(),
        'destination_id' => $main->standaloneDockers()->firstOrFail()->id,
    ]);
    $app->additional_servers()->attach($replica->id, ['standalone_docker_id' => $replica->standaloneDockers()->firstOrFail()->id]);
    Service::factory()->create([
        'environment_id' => $environment->id,
        'server_id' => $hidden->id,
        'destination_id' => $hidden->standaloneDockers()->firstOrFail()->id,
    ]);
    $member->teams()->attach($team, ['role' => 'member', 'access' => json_encode([
        ['scope' => 'resource', 'uuid' => $app->uuid, 'levels' => ['read']],
    ])]);

    $read = function (User $user, ?string $binary, string $source) use ($team) {
        config(['ui.go_web_projects' => $binary]);
        app()->forgetScopedInstances();
        Once::flush();
        $this->actingAs($user->fresh());
        session(['currentTeam' => $team]);
        $response = $this->get('/projects', ['X-Inertia' => 'true', 'X-Requested-With' => 'XMLHttpRequest'])
            ->assertOk()->assertJsonPath('component', 'Project/Index');
        if ($binary !== null) {
            $response->assertHeader('X-Coolify-Project-Summary', $source);
        }

        return $response->json('props.projects');
    };
    $binary = getenv('COOLIFY_TEST_WEB_PROJECTS');
    $all = $read($owner, null, 'php');
    expect(array_column($all, 'name'))->toBe(['Bookshop', 'Empty'])
        ->and(array_column($all, 'resourceCount'))->toBe([2, 0])
        ->and($all[0]['serverNames'])->toBe(['Internal', 'Node 2', 'Node 10']);
    expect($read($owner, $binary, 'go'))->toBe($all);
    $firstPage = $this->get('/projects')->assertOk()->assertHeader('X-Coolify-Project-Summary', 'go');
    expect($firstPage->viewData('page')['props']['projects'])->toEqual($all);

    $some = $read($member, null, 'php');
    expect($some)->toHaveCount(1)
        ->and($some[0]['resourceCount'])->toBe(1)
        ->and($some[0]['serverNames'])->toBe(['Node 2', 'Node 10'])
        ->and($some[0]['settingsHref'])->toBeNull();
    expect($read($member, $binary, 'go'))->toBe($some)
        ->and($read($member, $binary.'.missing', 'php'))->toBe($some);
})->skip(! getenv('COOLIFY_TEST_WEB_PROJECTS'), 'Requires scripts/test-laravel-go.');
