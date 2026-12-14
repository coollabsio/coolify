<?php

use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->user->teams()->attach($this->team, ['role' => 'owner']);
    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->first()
        ?? StandaloneDocker::factory()->create(['server_id' => $this->server->id]);
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);

    $compose = "services:\n  app:\n    image: nginx:2\n";
    Cache::flush();
    Cache::forever(service_templates_cache_key(), [
        'fetched_at' => now()->toIso8601String(),
        'json' => json_encode(['demo' => ['compose' => base64_encode($compose)]]),
    ]);
});

it('marks services with an available template update on the resource list', function (string $serviceType, bool $updateAvailable) {
    $service = Service::factory()->create([
        'service_type' => $serviceType,
        'environment_id' => $this->environment->id,
        'server_id' => $this->server->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'template_reference_hash' => 'stale',
    ]);

    $html = $this->get(route('project.resource.index', [
        'project_uuid' => $this->project->uuid,
        'environment_uuid' => $this->environment->uuid,
    ]))->assertOk()->getContent();

    // @js() embeds the list as JSON with unicode-escaped quotes.
    $entry = str_replace('"', '\u0022', '"uuid":"'.$service->uuid.'"');
    $flag = str_replace('"', '\u0022', '"updateAvailable":'.($updateAvailable ? 'true' : 'false'));
    expect($html)->toContain($entry)
        ->and(str($html)->after($entry)->before('}')->value())->toContain($flag);
})->with([
    'template changed since the service was created' => ['demo', true],
    'no template of this type' => ['custom', false],
]);
