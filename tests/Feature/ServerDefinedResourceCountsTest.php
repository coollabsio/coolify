<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;

uses(RefreshDatabase::class);

it('counts the resources of every server like definedResources does', function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0]));
    $team = Team::factory()->create();
    [$web, $db, $empty] = collect(['web', 'db', 'empty'])
        ->map(fn ($name) => Server::factory()->create(['team_id' => $team->id, 'name' => $name]))->all();
    $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $team->id])->id]);
    $on = function (Server $server): array {
        $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();

        return ['destination_id' => $destination->id, 'destination_type' => $destination->getMorphClass()];
    };

    $app = Application::factory()->create(['environment_id' => $environment->id] + $on($web));
    Application::factory()->create(['environment_id' => $environment->id] + $on($web));
    $deletedApp = Application::factory()->create(['environment_id' => $environment->id] + $on($db));
    DB::table('additional_destinations')->insert([
        ['application_id' => $app->id, 'server_id' => $db->id, 'standalone_docker_id' => $on($db)['destination_id']],
        ['application_id' => $deletedApp->id, 'server_id' => $web->id, 'standalone_docker_id' => $on($web)['destination_id']],
    ]);
    $deletedApp->delete();
    $database = ['environment_id' => $environment->id, 'image' => 'postgres:16-alpine', 'postgres_password' => 'p'] + $on($db);
    StandalonePostgresql::forceCreate(['id' => 0, 'name' => 'coolify-db'] + $database);
    StandalonePostgresql::create(['name' => 'pg'] + $database);
    StandaloneRedis::create(['name' => 'cache', 'environment_id' => $environment->id, 'redis_password' => 'p'] + $on($db));
    Service::factory()->create(['environment_id' => $environment->id, 'server_id' => $web->id] + $on($web));

    $servers = Server::whereIn('id', [$web->id, $db->id, $empty->id])->get();
    $expected = $servers->mapWithKeys(fn (Server $server) => [$server->id => $server->definedResources()->count()])->all();

    expect(Server::definedResourceCounts($servers))
        ->toBe($expected)
        ->toBe([$web->id => 3, $db->id => 3, $empty->id => 0]);
});
