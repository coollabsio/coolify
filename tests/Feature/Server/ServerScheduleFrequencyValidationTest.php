<?php

use App\Jobs\ServerCheckJob;
use App\Jobs\ServerManagerJob;
use App\Jobs\ValidateAndInstallServerJob;
use App\Livewire\Server\Advanced;
use App\Livewire\Server\DockerCleanup;
use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use App\Services\ServerTransfer\ServerTransferExporter;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Storage;
use Livewire\Livewire;

uses(RefreshDatabase::class);

/** A step that the scheduler's cron library cannot evaluate. */
const SCHEDULE_FREQUENCY_NEGATIVE_STEP = '* * * * */-1';

beforeEach(function () {
    Server::flushIdentityMap();
    Process::fake();
    Storage::fake('ssh-keys');
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true, 'instance_timezone' => 'UTC']);
    config(['constants.coolify.self_hosted' => true]);

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);

    $this->privateKey = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $this->server = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => $this->privateKey->id, 'ip' => '10.66.0.30']);
});

afterEach(function () {
    Carbon::setTestNow();
});

test('the advanced server page does not store an invalid disk usage check frequency on an instant save', function () {
    Livewire::actingAs($this->user)->test(Advanced::class, ['server_uuid' => $this->server->uuid])
        ->set('serverDiskUsageCheckFrequency', SCHEDULE_FREQUENCY_NEGATIVE_STEP)
        ->set('backupCompressionCpuPercentage', 50)
        ->call('instantSave')
        ->assertNotDispatched('success');

    $settings = $this->server->settings->fresh();
    expect($settings->server_disk_usage_check_frequency)->toBe('0 23 * * *')
        ->and((int) $settings->backup_compression_cpu_percentage)->not->toBe(50);
});

test('the docker cleanup page does not store an invalid cleanup frequency on an instant save', function () {
    $before = $this->server->settings->docker_cleanup_frequency;

    Livewire::actingAs($this->user)->test(DockerCleanup::class, ['server_uuid' => $this->server->uuid])
        ->set('dockerCleanupFrequency', SCHEDULE_FREQUENCY_NEGATIVE_STEP)
        ->call('instantSave')
        ->assertNotDispatched('success');

    expect($this->server->settings->fresh()->docker_cleanup_frequency)->toBe($before);
});

test('a server import with an invalid server check frequency or basic auth hash cost is refused', function (string $path, mixed $value) {
    Queue::fake([ValidateAndInstallServerJob::class]);
    $destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    Application::factory()->create([
        'environment_id' => $project->environments()->first()->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $bundle = app(ServerTransferExporter::class)->export($this->server);
    data_set($bundle, $path, $value);
    $token = $this->user->createToken('import', ['read', 'write', 'deploy'])->plainTextToken;

    $this->withToken($token)
        ->postJson('/api/v1/servers/import', ['bundle' => $bundle, 'dry_run' => true])
        ->assertStatus(422);
})->with([
    'patch check frequency' => ['server.settings.patch_check_frequency', SCHEDULE_FREQUENCY_NEGATIVE_STEP],
    'disk usage check frequency' => ['server.settings.server_disk_usage_check_frequency', SCHEDULE_FREQUENCY_NEGATIVE_STEP],
    'docker cleanup frequency' => ['server.settings.docker_cleanup_frequency', '59-1e400 * * * *'],
    'bcrypt cost' => ['projects.0.environments.0.applications.0.attributes.http_basic_auth_bcrypt_cost', 31],
    'argon2id memory cost' => ['projects.0.environments.0.applications.0.attributes.http_basic_auth_argon2id_memory_cost', 1048576],
    'argon2id time cost' => ['projects.0.environments.0.applications.0.attributes.http_basic_auth_argon2id_time_cost', 32767],
]);

test('a server with a frequency that the scheduler cannot evaluate does not stop the checks of later servers', function () {
    Carbon::setTestNow('2026-07-11 12:00:00');
    Queue::fake();
    $this->server->settings->forceFill(['patch_check_frequency' => SCHEDULE_FREQUENCY_NEGATIVE_STEP])->saveQuietly();
    $otherTeam = Team::factory()->create();
    $later = Server::factory()->create([
        'team_id' => $otherTeam->id,
        'sentinel_updated_at' => now()->subHour(),
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $otherTeam->id])->id,
    ]);

    (new ServerManagerJob)->handle();

    Queue::assertPushed(ServerCheckJob::class, fn (ServerCheckJob $job) => $job->server->id === $later->id);
});
