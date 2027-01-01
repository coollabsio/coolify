<?php

use App\Actions\Database\StartDatabaseProxy;
use App\Actions\Database\StopDatabaseProxy;
use App\Actions\Docker\GetContainersStatus;
use App\Jobs\PushServerUpdateJob;
use App\Models\Environment;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Notifications\Container\ContainerRestarted;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Sleep;
use Symfony\Component\Yaml\Yaml;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Cache::flush();
    Queue::fake();
    Notification::fake();

    $this->team = Team::factory()->create();
    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $this->server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $destination = $this->server->standaloneDockers()->firstOrFail();
    $this->database = StandalonePostgresql::create([
        'name' => 'public-db',
        'postgres_user' => 'postgres',
        'postgres_password' => encrypt('password'),
        'postgres_db' => 'app',
        'image' => 'postgres:16-alpine',
        'is_public' => true,
        'public_port' => 54321,
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
});

function sentinelPushWithProxy(Server $server, StandalonePostgresql $database, array $proxyLabels): void
{
    (new PushServerUpdateJob($server, [
        'containers' => [
            [
                'name' => $database->uuid,
                'state' => 'running',
                'health_status' => 'healthy',
                'labels' => ['coolify.managed' => true, 'com.docker.compose.service' => $database->uuid],
            ],
            [
                'name' => "{$database->uuid}-proxy",
                'state' => 'running',
                'health_status' => 'healthy',
                'labels' => ['com.docker.compose.service' => "{$database->uuid}-proxy", ...$proxyLabels],
            ],
        ],
        'filesystem_usage_root' => ['used_percentage' => 10],
    ]))->handle();
}

function statusCheckWithProxy(Server $server, StandalonePostgresql $database, array $proxyLabels): void
{
    GetContainersStatus::run($server->fresh(), collect([
        [
            'Name' => '/'.$database->uuid,
            'State' => ['Status' => 'running', 'Health' => ['Status' => 'healthy']],
            'RestartCount' => 0,
            'Config' => ['Labels' => [
                'coolify.managed' => 'true',
                'coolify.type' => 'database',
                'com.docker.compose.service' => $database->uuid,
            ]],
        ],
        [
            'Name' => "/{$database->uuid}-proxy",
            'State' => ['Status' => 'running', 'Health' => ['Status' => 'healthy']],
            'RestartCount' => 0,
            'Config' => ['Labels' => ['com.docker.compose.service' => "{$database->uuid}-proxy", ...$proxyLabels]],
        ],
    ]), collect());
}

it('recreates a running TCP proxy that an older Coolify version started, once', function () {
    sentinelPushWithProxy($this->server, $this->database, []);
    sentinelPushWithProxy($this->server, $this->database, []);

    StartDatabaseProxy::assertPushed(1);
    Notification::assertNotSentTo($this->team, ContainerRestarted::class);
});

it('keeps a running TCP proxy that has the current configuration', function () {
    sentinelPushWithProxy($this->server, $this->database, [
        StartDatabaseProxy::CONFIG_VERSION_LABEL => StartDatabaseProxy::CONFIG_VERSION,
    ]);

    StartDatabaseProxy::assertNotPushed();
});

it('recreates an outdated TCP proxy in the SSH status check', function () {
    StartDatabaseProxy::shouldRun()->once();

    statusCheckWithProxy($this->server, $this->database, []);
    statusCheckWithProxy($this->server, $this->database, []);
});

it('keeps a current TCP proxy in the SSH status check', function () {
    StartDatabaseProxy::shouldRun()->never();

    statusCheckWithProxy($this->server, $this->database, [
        StartDatabaseProxy::CONFIG_VERSION_LABEL => StartDatabaseProxy::CONFIG_VERSION,
    ]);
});

it('starts a missing TCP proxy once when a push repeats the database container', function () {
    $container = [
        'name' => $this->database->uuid,
        'state' => 'running',
        'health_status' => 'healthy',
        'labels' => ['coolify.managed' => true, 'com.docker.compose.service' => $this->database->uuid],
    ];

    (new PushServerUpdateJob($this->server, [
        'containers' => array_fill(0, 5, $container),
        'filesystem_usage_root' => ['used_percentage' => 10],
    ]))->handle();

    StartDatabaseProxy::assertPushed(1);
});

it('stops an orphaned TCP proxy once when a push repeats the database container', function () {
    $this->database->update(['is_public' => false]);
    $container = [
        'name' => $this->database->uuid,
        'state' => 'running',
        'health_status' => 'healthy',
        'labels' => ['coolify.managed' => true, 'com.docker.compose.service' => $this->database->uuid],
    ];

    (new PushServerUpdateJob($this->server, [
        'containers' => [
            ...array_fill(0, 5, $container),
            ['name' => "{$this->database->uuid}-proxy", 'state' => 'running', 'health_status' => 'healthy', 'labels' => []],
        ],
        'filesystem_usage_root' => ['used_percentage' => 10],
    ]))->handle();

    StopDatabaseProxy::assertPushed(1);
});

it('labels a new TCP proxy with the current configuration and removes the old one only after the pull', function () {
    $scripts = [];
    Process::fake(function ($process) use (&$scripts) {
        $script = remoteProcessScript($process);
        $scripts[] = is_array($script) ? implode("\n", $script) : $script;

        return Process::result(output: '');
    });

    StartDatabaseProxy::run($this->database->fresh());

    $script = implode("\n", $scripts);
    preg_match("/echo '([A-Za-z0-9+\/=]+)' \| base64 -d \| tee [^ ]+docker-compose\.yaml/", $script, $matches);
    $compose = Yaml::parse(base64_decode($matches[1]));
    $pull = strpos($script, 'docker pull nginx:stable-alpine');
    $remove = strpos($script, dockerRemoveCommand("{$this->database->uuid}-proxy"));
    $up = strpos($script, 'docker-compose.yaml up -d');

    expect($compose['services']["{$this->database->uuid}-proxy"]['labels'])
        ->toBe([StartDatabaseProxy::CONFIG_VERSION_LABEL => StartDatabaseProxy::CONFIG_VERSION])
        ->and($pull)->not->toBeFalse()
        ->and($remove)->toBeGreaterThan($pull)
        ->and($up)->toBeGreaterThan($remove);
});

it('keeps a private port closed when a stale start runs after stop', function () {
    fakeRemoteProcesses([]);
    $stale = $this->database->fresh();
    $this->database->update(['is_public' => false]);
    StopDatabaseProxy::run($this->database);

    StartDatabaseProxy::run($stale);

    expect($this->database->fresh()->public_port)->toEqual(54321);
    Process::assertDidntRun(fn ($process) => str_contains(remoteProcessScript($process), 'docker compose'));
});

it('leaves the proxy of a newer start alone when the settings change during the image pull', function (array $changes) {
    $this->server->update(['user' => 'deploy']);
    fakeRemoteProcesses([
        '*docker pull*' => function () use ($changes) {
            $this->database->update($changes);

            return Process::result();
        },
    ]);

    StartDatabaseProxy::run($this->database->fresh());

    expect($this->database->fresh()->only(array_keys($changes)))->toEqual($changes);
    Process::assertDidntRun(fn ($process) => str_contains(remoteProcessScript($process), '/proxy/')
        || str_contains(remoteProcessScript($process), "{$this->database->uuid}-proxy"));
})->with([
    'database became private' => [['is_public' => false]],
    'public port changed' => [['public_port' => 54322]],
    'public port timeout changed' => [['public_port_timeout' => 60]],
]);

it('does not change the proxy while another change of the same proxy runs', function (string $action) {
    Sleep::fake(syncWithCarbon: true);
    fakeRemoteProcesses([]);

    StartDatabaseProxy::whileLocked($this->database->uuid, function () use ($action) {
        expect(fn () => $action::run($this->database->fresh()))->toThrow(RuntimeException::class, 'still in progress');
    });

    expect($this->database->fresh()->is_public)->toBeTrue();
    Process::assertDidntRun(fn ($process) => str_contains(remoteProcessScript($process), "{$this->database->uuid}-proxy"));
})->with([StartDatabaseProxy::class, StopDatabaseProxy::class]);

it('can stop the proxy after a start failed on the server', function () {
    fakeRemoteProcesses([
        '*docker-compose.yaml up -d*' => Process::result(errorOutput: 'no space left on device', exitCode: 1),
    ]);
    Sleep::fake(syncWithCarbon: true);

    expect(fn () => StartDatabaseProxy::run($this->database->fresh()))->toThrow(RuntimeException::class, 'no space left on device');
    StopDatabaseProxy::run($this->database->fresh());

    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), "{$this->database->uuid}-proxy")
        && ! str_contains(remoteProcessScript($process), 'docker compose'));
});
