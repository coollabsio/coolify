<?php

use App\Jobs\ServerCheckJob;
use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Queue::fake();
    InstanceSettings::forceCreate(['id' => 0]);

    $team = Team::factory()->create();
    $privateKey = PrivateKey::factory()->create(['team_id' => $team->id]);
    $this->mainServer = Server::factory()->create(['team_id' => $team->id, 'private_key_id' => $privateKey->id, 'ip' => '203.0.113.61']);
    $this->additionalServer = Server::factory()->create(['team_id' => $team->id, 'private_key_id' => $privateKey->id, 'ip' => '203.0.113.62']);
    $this->additionalServer->settings->forceFill(['is_reachable' => false])->save();

    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $makeApplication = fn (Server $server) => Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => StandaloneDocker::where('server_id', $server->id)->firstOrFail()->id,
        'destination_type' => StandaloneDocker::class,
        'status' => 'running:healthy',
    ]);

    $this->multiServerApplication = $makeApplication($this->mainServer);
    $additionalDestination = StandaloneDocker::where('server_id', $this->additionalServer->id)->firstOrFail();
    $this->multiServerApplication->additional_networks()->attach($additionalDestination->id, [
        'server_id' => $this->additionalServer->id,
        'status' => 'running:healthy',
    ]);
    $this->applicationOnUnreachableServer = $makeApplication($this->additionalServer);
});

afterEach(function () {
    Server::flushIdentityMap();
});

test('an unreachable additional server marks only its own destination of a multi-server application exited', function () {
    (new ServerCheckJob($this->additionalServer->fresh()))->handle();

    expect($this->multiServerApplication->fresh()->status)->toBe('degraded:healthy')
        ->and(DB::table('additional_destinations')
            ->where('application_id', $this->multiServerApplication->id)
            ->where('server_id', $this->additionalServer->id)
            ->value('status'))->toBe('exited')
        ->and($this->applicationOnUnreachableServer->fresh()->status)->toBe('exited:unhealthy');
});

test('an unreachable server marks the previews of its applications exited', function () {
    $preview = ApplicationPreview::create([
        'application_id' => $this->applicationOnUnreachableServer->id,
        'pull_request_id' => 7,
        'pull_request_html_url' => 'https://github.com/example/repo/pull/7',
        'status' => 'running:healthy',
    ]);

    (new ServerCheckJob($this->additionalServer->fresh()))->handle();

    expect($preview->fresh()->status)->toBe('exited');
});
