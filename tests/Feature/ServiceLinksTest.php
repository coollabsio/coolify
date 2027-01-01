<?php

use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\Team;
use App\Models\User;
use App\View\Components\Services\Links;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

it('builds service links from readable published ports and their Compose defaults', function (?string $value, bool $locked, string $role, ?int $expected) {
    InstanceSettings::unguarded(fn () => InstanceSettings::create(['id' => 0, 'fqdn' => 'https://coolify.test']));
    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user, ['role' => $role]);
    $this->actingAs($user);

    $server = Server::factory()->create(['team_id' => $team->id]);
    $project = Project::factory()->create(['team_id' => $team->id]);
    $service = Service::factory()->create([
        'server_id' => $server->id,
        'destination_id' => $server->standaloneDockers()->firstOrFail()->id,
        'environment_id' => $project->environments()->firstOrFail()->id,
        'docker_compose_raw' => <<<'YAML'
services:
  web:
    image: nginx:alpine
    ports:
      - "18081:81"
      - target: 8080
        published: '${PORT:-8080}'
YAML,
    ]);
    $service->parse();
    $service->environment_variables()->where('key', 'PORT')->delete();
    if ($value !== null) {
        $service->environment_variables()->create(['key' => 'PORT', 'value' => $value, 'is_shown_once' => $locked]);
    }

    $links = (new Links($service->fresh()))->links;
    $expectedLinks = ['https://coolify.test:18081'];
    if ($expected !== null) {
        $expectedLinks[] = "https://coolify.test:{$expected}";
    }
    expect($service->applications()->firstOrFail()->ports)->toBe('18081:81,${PORT:-8080}:8080')
        ->and($links->all())->toBe($expectedLinks);
})->with([
    'unset' => [null, false, 'owner', 8080],
    'empty' => ['', false, 'owner', 8080],
    'override' => ['18082', false, 'owner', 18082],
    'invalid' => ['65536', false, 'owner', null],
    'locked' => ['18082', true, 'owner', null],
    'read-only member' => ['18082', false, 'member', null],
]);
