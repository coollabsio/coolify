<?php

use App\Actions\Shared\CloneVolumeDataWithSourceStopped;
use App\Jobs\ApplicationDeploymentJob;
use App\Jobs\VolumeCloneJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use App\Queue\GoVolumeTransfer;
use App\Services\Access\BuildServerAccess;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Queue\CallQueuedClosure;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Once;
use Illuminate\Support\Sleep;

uses(RefreshDatabase::class);

const BUILD_SERVER_QUEUED_REFUSAL = 'This application builds on a build server of the team, and its build settings changed while the deployment waited in the queue. A user with write access on the whole team must deploy it again.';

beforeEach(function () {
    Server::flushIdentityMap();
    Queue::fake();
    Notification::fake();
    Http::fake();
    Sleep::fake();
    fakeRemoteProcesses([
        '*docker version --format*' => '27.0.1',
        '*echo $HOME*' => '/root',
        '*git ls-remote*' => str_repeat('a', 40)."\trefs/heads/main",
    ]);
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true, 'is_mcp_server_enabled' => true]);
    Once::flush();

    $this->team = Team::factory()->create();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $key = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $newServer = function (string $role) use ($key): Server {
        $server = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => $key->id]);
        $server->settings()->update(['ssh_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl', 'is_reachable' => true, 'is_usable' => true, 'server_role' => $role]);

        return $server->fresh();
    };
    $server = $newServer('both');
    $this->builder = $newServer('build');
    $this->application = Application::factory()->create([
        'environment_id' => Environment::factory()->create(['project_id' => $project->id])->id,
        'destination_id' => $server->standaloneDockers()->sole()->id,
        'destination_type' => $server->standaloneDockers()->sole()->getMorphClass(),
        'git_repository' => 'https://git.example.com/acme/shop',
        'git_branch' => 'main',
        'build_pack' => 'dockerfile',
        'docker_registry_image_name' => 'registry.example.com/acme/shop',
    ]);
    $this->application->settings->update(['is_build_server_enabled' => true]);
    $this->application->environment_variables()->create(['key' => 'FLAGS', 'value' => 'a', 'is_preview' => true, 'is_buildtime' => true]);

    $this->admin = User::factory()->create();
    $this->team->members()->attach($this->admin->id, ['role' => 'admin']);
    $this->token = $this->admin->createToken('queued', ['root'], null, $this->team->id)->plainTextToken;
    $this->member = User::factory()->create();
    $this->team->members()->attach($this->member->id, ['role' => 'member', 'access' => json_encode([['scope' => 'project', 'uuid' => $project->uuid, 'levels' => ['write']]])]);
});

afterEach(function () {
    Server::flushIdentityMap();
});

/** The admin queues a deployment through the API. */
function buildServerQueuedDeployment(string $action = 'start'): ApplicationDeploymentQueue
{
    test()->withToken(test()->token)->postJson('/api/v1/applications/'.test()->application->uuid."/$action")->assertOk();
    app('auth')->forgetGuards();

    return ApplicationDeploymentQueue::sole();
}

/** Runs the job as the queue worker does. */
function buildServerQueuedRun(ApplicationDeploymentQueue $deployment): ApplicationDeploymentQueue
{
    Server::flushIdentityMap();
    $job = new ApplicationDeploymentJob($deployment->id);
    try {
        $job->handle();
    } catch (Throwable $e) {
        $job->failed($e);
    }

    return $deployment->fresh();
}

test('a deployment builds on a build server only with the build settings that the user queued', function (Closure $change, bool $refused, ?Closure $before = null, string $action = 'start') {
    $before?->call($this);
    $deployment = buildServerQueuedDeployment($action);
    $change->call($this, $this->application->fresh());

    $deployment = buildServerQueuedRun($deployment);

    expect(str_contains((string) $deployment->logs, BUILD_SERVER_QUEUED_REFUSAL))->toBe($refused, (string) $deployment->logs)
        ->and(str_contains((string) $deployment->logs, 'Found a suitable build server'))->toBe(! $refused && $this->application->settings->fresh()->is_build_server_enabled, (string) $deployment->logs);
    if ($refused) {
        expect($deployment->status)->toBe('failed');
    }
})->with([
    'no change' => [fn () => null, false],
    'another build setting' => [fn (Application $application) => $application->update(['dockerfile_target_build' => 'other']), true],
    'another build setting before a restart' => [fn (Application $application) => $application->update(['dockerfile_target_build' => 'other']), true, null, 'restart'],
    'another build-time variable of previews' => [fn (Application $application) => $application->environment_variables_preview()->sole()->update(['value' => 'b']), true],
    'a removed build-time variable of previews' => [fn (Application $application) => $application->environment_variables_preview()->sole()->delete(), true],
    'another runtime setting' => [fn (Application $application) => $application->update(['health_check_path' => '/up']), false],
    'another runtime variable' => [fn (Application $application) => $application->environment_variables()->create(['key' => 'MODE', 'value' => 'x', 'is_buildtime' => false, 'is_preview' => false]), false],
    'a change after the build server was not reachable' => [function (Application $application) {
        $this->builder->settings()->update(['is_reachable' => true]);
        $application->update(['dockerfile_target_build' => 'other']);
    }, true, fn () => $this->builder->settings()->update(['is_reachable' => false])],
    'a change by a member who lost access after it' => [function (Application $application) {
        $application->update(['dockerfile_target_build' => 'other']);
        $this->team->members()->detach($this->member->id);
    }, true],
    'a change in a team without limited members' => [fn (Application $application) => $application->update(['dockerfile_target_build' => 'other']), false, fn () => $this->team->members()->detach($this->member->id)],
    'a change of an application that builds on its own server' => [fn (Application $application) => $application->update(['dockerfile_target_build' => 'other']), false, fn () => $this->application->settings->update(['is_build_server_enabled' => false])],
]);

test('a deployment that a member with access to one project queued never builds on a build server', function (Closure $change, bool $refused) {
    $this->application->settings->update(['is_build_server_enabled' => false]);
    $access = [['scope' => 'project', 'uuid' => $this->application->environment->project->uuid]];
    $this->team->members()->updateExistingPivot($this->member->id, ['access' => json_encode([[...$access[0], 'levels' => ['write', 'deploy']]])]);
    $token = $this->member->createToken('member', ['read', 'write', 'deploy'], null, $this->team->id);
    $token->accessToken->forceFill(['scopes' => $access])->save();
    $this->token = $token->plainTextToken;
    $deployment = buildServerQueuedDeployment();
    $change->call($this);

    $deployment = buildServerQueuedRun($deployment);

    expect(str_contains((string) $deployment->logs, 'You need write access on the whole team to deploy it.'))->toBe($refused, (string) $deployment->logs)
        ->and((string) $deployment->logs)->not->toContain('Found a suitable build server')
        ->and($deployment->build_server_id)->toBeNull();
    if ($refused) {
        expect($deployment->status)->toBe('failed');
    }
})->with([
    'no change' => [fn () => null, false],
    'the server changes to deployments only' => [fn () => $this->application->destination->server->settings()->update(['server_role' => 'deployment']), true],
    'an admin turns on build servers' => [fn () => $this->application->settings->update(['is_build_server_enabled' => true]), true],
]);

test('a clone with volume data starts its source again only with the build settings of the clone', function (?Closure $change, bool $refused, bool $fromGo) {
    $this->application->update(['status' => 'running:healthy']);
    $volume = fn (): LocalPersistentVolume => LocalPersistentVolume::create(['name' => fake()->uuid(), 'mount_path' => '/data', 'resource_id' => $this->application->id, 'resource_type' => $this->application->getMorphClass()]);
    $server = $this->application->destination->server;
    Bus::fake();
    $this->actingAs($this->admin);
    if ($fromGo) {
        $configuration = BuildServerAccess::queuedConfiguration($this->application);
        app('auth')->forgetGuards();
        GoVolumeTransfer::dispatch($this->application, $server, $server, [
            ['source' => 'source', 'target' => 'target', 'volume' => $volume()->id],
        ], configuration: $configuration);
    } else {
        CloneVolumeDataWithSourceStopped::run($this->application->fresh(), [new VolumeCloneJob('source', 'target', $server, $server, $volume())]);
        app('auth')->forgetGuards();
    }
    $change?->call($this, $this->application->fresh());

    // The worker runs the last job of the chain, which starts the source again.
    $jobs = Bus::dispatched(CallQueuedClosure::class)->sole()->chained;
    app()->call([unserialize(end($jobs)), 'handle']);
    $deployment = buildServerQueuedRun(ApplicationDeploymentQueue::sole());

    expect(str_contains((string) $deployment->logs, BUILD_SERVER_QUEUED_REFUSAL))->toBe($refused, (string) $deployment->logs)
        ->and(str_contains((string) $deployment->logs, 'Found a suitable build server'))->toBe(! $refused, (string) $deployment->logs);
})->with([
    'no change' => [null, false],
    'another build setting' => [fn (Application $application) => $application->update(['dockerfile_target_build' => 'other']), true],
])->with(['PHP' => false, 'Go handoff' => true]);

test('the settings of a deployment that did not finish are not deployed settings', function (string $status) {
    $deployment = buildServerQueuedDeployment();
    expect($deployment->configuration_snapshot)->not->toBeNull()
        ->and($deployment->configuration_hash)->toBeNull()
        ->and($deployment->configuration_diff)->toBeNull();
    $deployment->update(['status' => $status, 'build_server_id' => $this->builder->id]);

    $application = $this->application->fresh();
    expect($application->pendingDeploymentConfigurationDiff()->isLegacyFallback())->toBeTrue()
        ->and($application->builtOnBuildServerWithCurrentSettings())->toBeFalse();
})->with(['queued', 'in_progress', 'failed', 'cancelled-by-user']);

test('the stored settings of a waiting deployment are not in the API and MCP answers', function () {
    $this->application->update(['dockerfile_target_build' => 'marker-target']);
    $deployment = buildServerQueuedDeployment();
    expect(json_encode($deployment->configuration_snapshot))->toContain('marker-target');

    $answers = [
        $this->withToken($this->token)->getJson('/api/v1/deployments')->assertOk(),
        $this->withToken($this->token)->getJson("/api/v1/deployments/{$deployment->deployment_uuid}")->assertOk(),
        $this->withToken($this->token)->getJson("/api/v1/deployments/applications/{$this->application->uuid}")->assertOk(),
        $this->withToken($this->token)->withHeaders(['Accept' => 'application/json, text/event-stream'])
            ->postJson('/mcp', ['jsonrpc' => '2.0', 'id' => 1, 'method' => 'tools/call', 'params' => ['name' => 'get_deployment', 'arguments' => ['uuid' => $deployment->deployment_uuid]]])->assertOk(),
    ];
    foreach ($answers as $answer) {
        expect($answer->content())->toContain($deployment->deployment_uuid)
            ->not->toContain('configuration_snapshot')
            ->not->toContain('marker-target');
    }
});
