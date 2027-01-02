<?php

use App\Enums\LoadBalancerStrategy;
use App\Jobs\ValidateAndInstallServerJob;
use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GithubRunnerConfig;
use App\Models\GitlabApp;
use App\Models\ImageScanIgnore;
use App\Models\ImageScanPolicy;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\ManagedDnsRecord;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\ResourceLink;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledTask;
use App\Models\ScheduledVolumeBackup;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneSqlite;
use App\Models\SwarmDocker;
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;
use App\Services\ServerTransfer\ServerTransferBundle;
use App\Services\ServerTransfer\ServerTransferClaimer;
use App\Services\ServerTransfer\ServerTransferExporter;
use App\Services\ServerTransfer\ServerTransferImporter;
use App\Services\ServerTransfer\TransferFinishChecklist;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Storage;
use Illuminate\Validation\ValidationException;
use phpseclib3\Crypt\RSA;
use Tests\TestCase;

uses(TestCase::class, RefreshDatabase::class);

beforeEach(function () {
    // A claim writes the owner marker on the host over SSH.
    Process::fake();
    Storage::fake('ssh-keys');
    // An import validates the claimed server over SSH; the sync test queue would run it.
    Queue::fake([ValidateAndInstallServerJob::class]);
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true, 'fqdn' => 'https://coolify-a.test']);

    $this->team = Team::factory()->create();
    $this->privateKey = PrivateKey::factory()->create(['team_id' => $this->team->id, 'name' => 'transfer-key']);
    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => $this->privateKey->id,
        'ip' => '10.55.0.10',
        'name' => 'source-server',
        'description' => 'Server to export',
        'port' => 22,
        'user' => 'root',
    ]);
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $this->destination->update(['name' => 'coolify', 'network' => 'coolify']);

    $this->project = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'Transfer Project']);
    $this->environment = $this->project->environments()->first()
        ?? Environment::factory()->create(['project_id' => $this->project->id, 'name' => 'production']);

    $this->application = Application::factory()->create([
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'name' => 'my-app',
        'git_repository' => 'https://github.com/example/app',
        'git_branch' => 'main',
        'build_pack' => 'nixpacks',
        'ports_exposes' => '3000',
        'git_ssh_known_hosts' => '[git.example.com]:2222 ssh-ed25519 AAAA',
        'fqdn' => 'https://app.example.com',
        'status' => 'running:healthy',
    ]);

    EnvironmentVariable::withoutEvents(function () {
        $env = new EnvironmentVariable;
        $env->forceFill([
            'key' => 'APP_SECRET',
            'value' => 'super-secret-value',
            'resourceable_type' => Application::class,
            'resourceable_id' => $this->application->id,
            'is_preview' => false,
            'is_runtime' => true,
            'is_buildtime' => true,
        ]);
        $env->uuid = new_public_id();
        $env->save();
    });

    LocalPersistentVolume::create([
        'name' => $this->application->uuid.'-data',
        'mount_path' => '/app/data',
        'host_path' => null,
        'resource_type' => $this->application->getMorphClass(),
        'resource_id' => $this->application->id,
    ]);

    ScheduledTask::create([
        'name' => 'nightly',
        'command' => 'php artisan schedule:run',
        'frequency' => '0 0 * * *',
        'application_id' => $this->application->id,
        'team_id' => $this->team->id,
        'enabled' => true,
    ]);

    StandalonePostgresql::withoutEvents(function () {
        $database = new StandalonePostgresql;
        $database->forceFill([
            'name' => 'app-db',
            'postgres_user' => 'postgres',
            'postgres_password' => 'db-password-secret',
            'postgres_db' => 'app',
            'environment_id' => $this->environment->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
            'status' => 'running:healthy',
        ]);
        $database->uuid = new_public_id();
        $database->save();
        $this->database = $database;
    });

    LocalPersistentVolume::create([
        'name' => 'postgres-data-'.$this->database->uuid,
        'mount_path' => '/var/lib/postgresql/data',
        'resource_type' => $this->database->getMorphClass(),
        'resource_id' => $this->database->id,
    ]);

    SharedEnvironmentVariable::create([
        'key' => 'SHARED_API_KEY',
        'value' => 'shared-secret',
        'type' => 'server',
        'server_id' => $this->server->id,
        'team_id' => $this->team->id,
        'is_literal' => true,
    ]);

    $this->appTag = Tag::create([
        'name' => 'transfer-demo',
        'team_id' => $this->team->id,
    ]);
    $this->application->tags()->attach($this->appTag->id);

    $this->dbTag = Tag::create([
        'name' => 'critical',
        'team_id' => $this->team->id,
    ]);
    $this->database->tags()->attach($this->dbTag->id);

    $this->backup = ScheduledDatabaseBackup::create([
        'uuid' => new_public_id(),
        'team_id' => $this->team->id,
        'enabled' => true,
        'save_s3' => false,
        'frequency' => '0 2 * * *',
        'databases_to_backup' => 'app',
        'database_type' => $this->database->getMorphClass(),
        'database_id' => $this->database->id,
    ]);

    $this->service = Service::factory()->create([
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'server_id' => $this->server->id,
        'name' => 'demo-service',
        'docker_compose_raw' => "services:\n  whoami:\n    image: traefik/whoami\n",
    ]);

    $this->serviceTask = ScheduledTask::create([
        'name' => 'service-ping',
        'command' => 'echo ping',
        'frequency' => '*/15 * * * *',
        'service_id' => $this->service->id,
        'team_id' => $this->team->id,
        'enabled' => true,
        'use_shell' => false,
    ]);

    $this->exporter = app(ServerTransferExporter::class);
    $this->importer = app(ServerTransferImporter::class);
});

test('export includes server applications databases and secrets in plaintext', function () {
    $bundle = $this->exporter->export($this->server);

    expect($bundle['schema_version'])->toBe(ServerTransferBundle::SCHEMA_VERSION)
        ->and($bundle['server']['uuid'])->toBe($this->server->uuid)
        ->and($bundle['server']['ip'])->toBe('10.55.0.10')
        ->and($bundle['private_key']['private_key'])->toContain('BEGIN OPENSSH PRIVATE KEY')
        ->and($bundle['private_key']['fingerprint'])->toBe($this->privateKey->fingerprint)
        ->and($bundle['destinations'])->not->toBeEmpty()
        ->and($bundle['projects'])->toHaveCount(1)
        ->and($bundle['shared_environment_variables']['server'])->toHaveCount(1);

    $environment = $bundle['projects'][0]['environments'][0];
    expect($environment['applications'])->toHaveCount(1)
        ->and($environment['databases'])->toHaveCount(1)
        ->and($environment['services'])->toHaveCount(1);

    $app = $environment['applications'][0];
    $secret = collect($app['environment_variables'])->firstWhere('key', 'APP_SECRET');
    expect($app['uuid'])->toBe($this->application->uuid)
        ->and($app['attributes']['name'])->toBe('my-app')
        ->and($secret)->not->toBeNull()
        ->and($secret['value'])->toBe('super-secret-value')
        ->and($app['persistent_storages'])->toHaveCount(1)
        ->and($app['scheduled_tasks'])->toHaveCount(1)
        ->and($app['tags'])->toHaveCount(1)
        ->and($app['tags'][0]['name'])->toBe('transfer-demo');

    $db = $environment['databases'][0];
    expect($db['type'])->toBe('StandalonePostgresql')
        ->and($db['attributes']['postgres_password'])->toBe('db-password-secret')
        ->and($db['tags'])->toHaveCount(1)
        ->and($db['tags'][0]['name'])->toBe('critical')
        ->and($db['scheduled_backups'])->toHaveCount(1)
        ->and($db['scheduled_backups'][0]['frequency'])->toBe('0 2 * * *');

    $service = $environment['services'][0];
    expect($service['uuid'])->toBe($this->service->uuid)
        ->and($service['scheduled_tasks'])->toHaveCount(1)
        ->and($service['scheduled_tasks'][0]['name'])->toBe('service-ping')
        ->and($service['scheduled_tasks'][0]['use_shell'])->toBeFalse();
});

test('export refuses localhost coolify host', function () {
    $localhost = Server::factory()->create([
        'id' => 0,
        'team_id' => $this->team->id,
        'private_key_id' => $this->privateKey->id,
        'ip' => 'host.docker.internal',
    ]);

    $this->exporter->export($localhost);
})->throws(RuntimeException::class);

test('dry run import reports counts without creating server', function () {
    $bundle = $this->exporter->export($this->server);
    $before = Server::count();

    $result = $this->importer->import($bundle, teamId: $this->team->id, dryRun: true);

    expect($result['dry_run'])->toBeTrue()
        ->and($result['created']['applications'])->toBe(1)
        ->and($result['created']['databases'])->toBe(1)
        ->and(Server::count())->toBe($before);
});

test('round trip import preserves uuids secrets and related resources after source removal', function () {
    $this->application->forceFill(['git_https_username' => 'deploy-bot', 'git_https_password' => 'transfer-pat-secret'])->save();
    $bundle = $this->exporter->export($this->server);
    $originalServerUuid = $this->server->uuid;
    $originalAppUuid = $this->application->uuid;
    $originalDbUuid = $this->database->uuid;
    $originalDestUuid = $this->destination->uuid;
    $originalServiceUuid = $this->service->uuid;
    $originalBackupUuid = $this->backup->uuid;
    $originalServiceTaskUuid = $this->serviceTask->uuid;
    $keyMaterial = $this->privateKey->private_key;

    // Simulate handoff: source instance no longer owns the IP / records.
    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();
    Tag::query()->delete();
    ScheduledDatabaseBackup::query()->delete();
    ScheduledTask::query()->delete();
    // Same fingerprint cannot exist twice; remove source key so target re-creates it.
    $this->privateKey->delete();

    $result = $this->importer->import($bundle, teamId: $this->team->id, dryRun: false, preserveUuids: true, adoptMode: true);

    expect($result['dry_run'])->toBeFalse()
        ->and($result['server_uuid'])->toBe($originalServerUuid)
        ->and($result['created']['applications'])->toBe(1)
        ->and($result['created']['databases'])->toBe(1)
        ->and($result['created']['services'])->toBe(1);

    $server = Server::where('uuid', $originalServerUuid)->first();
    expect($server)->not->toBeNull()
        ->and($server->ip)->toBe('10.55.0.10')
        ->and($server->name)->toBe('source-server')
        ->and($server->privateKey->private_key)->toBe($keyMaterial)
        ->and(data_get($server->server_metadata, 'transfer.status'))->toBe('claimed')
        ->and(data_get($server->server_metadata, 'transfer.adopt_mode'))->toBeTrue();

    $destination = StandaloneDocker::where('server_id', $server->id)->where('uuid', $originalDestUuid)->first();
    expect($destination)->not->toBeNull();

    $app = Application::where('uuid', $originalAppUuid)->first();
    expect($app)->not->toBeNull()
        ->and($app->name)->toBe('my-app')
        ->and($app->fqdn)->toBe('https://app.example.com')
        ->and($app->git_ssh_known_hosts)->toBe('[git.example.com]:2222 ssh-ed25519 AAAA')
        ->and($app->environment_variables()->where('key', 'APP_SECRET')->first()?->value)->toBe('super-secret-value')
        ->and($app->persistentStorages)->toHaveCount(1)
        ->and($app->scheduled_tasks)->toHaveCount(1)
        ->and($app->tags()->pluck('name')->all())->toContain('transfer-demo')
        ->and($app->git_https_username)->toBe('deploy-bot')
        ->and($app->git_https_password)->toBe('transfer-pat-secret');

    $db = StandalonePostgresql::where('uuid', $originalDbUuid)->first();
    expect($db)->not->toBeNull()
        ->and($db->postgres_password)->toBe('db-password-secret')
        ->and($db->persistentStorages)->not->toBeEmpty()
        ->and($db->tags()->pluck('name')->all())->toContain('critical');

    $backup = ScheduledDatabaseBackup::where('uuid', $originalBackupUuid)->first();
    expect($backup)->not->toBeNull()
        ->and($backup->frequency)->toBe('0 2 * * *')
        ->and((bool) $backup->enabled)->toBeTrue()
        ->and($backup->database_id)->toBe($db->id);

    $service = Service::where('uuid', $originalServiceUuid)->first();
    expect($service)->not->toBeNull()
        ->and($service->name)->toBe('demo-service');

    $serviceTask = ScheduledTask::where('uuid', $originalServiceTaskUuid)->first();
    expect($serviceTask)->not->toBeNull()
        ->and($serviceTask->service_id)->toBe($service->id)
        ->and($serviceTask->name)->toBe('service-ping')
        ->and($serviceTask->command)->toBe('echo ping')
        ->and($serviceTask->use_shell)->toBeFalse();

    $shared = SharedEnvironmentVariable::query()
        ->where('server_id', $server->id)
        ->where('key', 'SHARED_API_KEY')
        ->first();
    expect($shared)->not->toBeNull()
        ->and($shared->value)->toBe('shared-secret');
});

test('an imported application and service keep their compose parser version and their variables', function () {
    $this->application->forceFill(['build_pack' => 'nixpacks', 'compose_parsing_version' => '3'])->saveQuietly();
    EnvironmentVariable::updateOrCreate(['key' => 'NIXPACKS_NODE_VERSION', 'resourceable_type' => $this->application->getMorphClass(), 'resourceable_id' => $this->application->id], ['value' => '18']);
    $this->service->forceFill(['compose_parsing_version' => '3'])->saveQuietly();
    $bundle = $this->exporter->export($this->server);
    $applicationUuid = $this->application->uuid;
    $serviceUuid = $this->service->uuid;
    removeTransferSourceResources($this);

    $this->importer->import($bundle, teamId: Team::factory()->create()->id);

    $application = Application::where('uuid', $applicationUuid)->firstOrFail();
    expect($application->compose_parsing_version)->toBe('3')
        ->and(Service::where('uuid', $serviceUuid)->value('compose_parsing_version'))->toBe('3')
        ->and($application->environment_variables()->where('key', 'NIXPACKS_NODE_VERSION')->pluck('value')->all())->toBe(['18']);
});

test('an imported Compose app keeps the image overrides of its security updates', function () {
    $overrides = ['web' => ['from' => 'nginx:1.27', 'to' => 'nginx:1.29']];
    $this->application->forceFill(['build_pack' => 'dockercompose', 'docker_compose_image_overrides' => $overrides])->saveQuietly();
    $bundle = $this->exporter->export($this->server);
    $applicationUuid = $this->application->uuid;
    removeTransferSourceResources($this);

    $this->importer->import($bundle, teamId: Team::factory()->create()->id);

    expect(Application::where('uuid', $applicationUuid)->firstOrFail()->docker_compose_image_overrides)->toBe($overrides);
});

test('an imported application keeps its replicas', function () {
    $this->application->forceFill(['replicas' => 3])->saveQuietly();
    $bundle = $this->exporter->export($this->server);
    $applicationUuid = $this->application->uuid;
    removeTransferSourceResources($this);

    $this->importer->import($bundle, teamId: Team::factory()->create()->id);

    expect(Application::where('uuid', $applicationUuid)->firstOrFail()->replicas)->toBe(3);
});

test('an imported application keeps its load balancer', function () {
    $this->application->forceFill([
        'load_balancer_strategy' => LoadBalancerStrategy::LeastConnections,
        'is_sticky_session_enabled' => true,
        'sticky_session_cookie_name' => 'app_replica',
        'sticky_session_max_age' => 86400,
    ])->saveQuietly();
    $bundle = $this->exporter->export($this->server);
    $applicationUuid = $this->application->uuid;
    removeTransferSourceResources($this);

    $this->importer->import($bundle, teamId: Team::factory()->create()->id);

    $application = Application::where('uuid', $applicationUuid)->firstOrFail();
    expect($application->load_balancer_strategy)->toBe(LoadBalancerStrategy::LeastConnections)
        ->and($application->is_sticky_session_enabled)->toBeTrue()
        ->and($application->sticky_session_cookie_name)->toBe('app_replica')
        ->and($application->sticky_session_max_age)->toBe(86400);
});

test('a static application keeps the port that the user set after turning on static', function () {
    $this->application->settings->forceFill(['is_static' => true])->save();
    $this->application->refresh()->forceFill(['ports_exposes' => '8080'])->saveQuietly();
    $bundle = $this->exporter->export($this->server);
    $applicationUuid = $this->application->uuid;
    removeTransferSourceResources($this);

    $this->importer->import($bundle, teamId: Team::factory()->create()->id);

    $application = Application::where('uuid', $applicationUuid)->firstOrFail();
    expect($application->ports_exposes)->toBe('8080')
        ->and($application->settings->is_static)->toBeTrue();
});

test('a swarm server gets only the destinations of the bundle', function () {
    $swarm = (new SwarmDocker)->forceFill(['uuid' => new_public_id(), 'name' => 'swarm', 'network' => 'swarm-overlay', 'server_id' => $this->server->id]);
    $swarm->saveQuietly();
    foreach ([$this->application, $this->database, $this->service] as $resource) {
        $resource->forceFill(['destination_type' => $swarm->getMorphClass(), 'destination_id' => $swarm->id])->saveQuietly();
    }
    $this->destination->delete();
    $this->server->settings->forceFill(['is_swarm_manager' => true])->saveQuietly();
    $bundle = $this->exporter->export($this->server->fresh());
    $serverUuid = $this->server->uuid;
    removeTransferSourceResources($this);

    $this->importer->import($bundle, teamId: Team::factory()->create()->id);

    $server = Server::where('uuid', $serverUuid)->firstOrFail();
    expect($server->standaloneDockers()->count())->toBe(0)
        ->and($server->swarmDockers()->pluck('network')->all())->toBe(['swarm-overlay']);
});

test('the public IPs of the server move with it', function () {
    $this->server->settings->forceFill(['public_ipv4' => '95.217.1.10', 'public_ipv6' => '2a01:4f8::10'])->saveQuietly();
    $bundle = $this->exporter->export($this->server->fresh());
    $serverUuid = $this->server->uuid;
    removeTransferSourceResources($this);

    $this->importer->import($bundle, teamId: Team::factory()->create()->id);

    expect(Server::where('uuid', $serverUuid)->firstOrFail()->settings)
        ->public_ipv4->toBe('95.217.1.10')
        ->public_ipv6->toBe('2a01:4f8::10');
});

test('variables with a legacy key that new variables cannot use move unchanged', function () {
    $variable = EnvironmentVariable::create(['key' => 'LEGACY_KEY', 'value' => 'legacy', 'resourceable_type' => $this->application->getMorphClass(), 'resourceable_id' => $this->application->id]);
    DB::table('environment_variables')->where('id', $variable->id)->update(['key' => 'legacy-key']);
    $shared = SharedEnvironmentVariable::create(['type' => 'server', 'server_id' => $this->server->id, 'team_id' => $this->team->id, 'key' => 'LEGACY_SHARED', 'value' => 'shared']);
    DB::table('shared_environment_variables')->where('id', $shared->id)->update(['key' => 'legacy-shared']);
    $bundle = $this->exporter->export($this->server);
    $applicationUuid = $this->application->uuid;
    removeTransferSourceResources($this);

    $this->importer->import($bundle, teamId: Team::factory()->create()->id);

    expect(Application::where('uuid', $applicationUuid)->firstOrFail()->environment_variables()->where('key', 'legacy-key')->value('value'))->toBe('legacy')
        ->and(SharedEnvironmentVariable::where('key', 'legacy-shared')->value('value'))->toBe('shared');
});

test('import validates the claimed server in the background, but a dry run does not', function () {
    $bundle = $this->exporter->export($this->server);
    $serverUuid = $this->server->uuid;

    $this->importer->import($bundle, teamId: $this->team->id, dryRun: true);
    Queue::assertNotPushed(ValidateAndInstallServerJob::class);

    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();

    $result = $this->importer->import($bundle, teamId: $this->team->id);

    expect($result['claimed'])->toBeTrue();
    Queue::assertPushed(ValidateAndInstallServerJob::class, 1);
    Queue::assertPushed(ValidateAndInstallServerJob::class, fn (ValidateAndInstallServerJob $job) => $job->server->uuid === $serverUuid);
});

test('import fails when server ip already exists', function () {
    $bundle = $this->exporter->export($this->server);

    $this->importer->import($bundle, teamId: $this->team->id);
})->throws(ValidationException::class);

test('the Cloudflare tunnel token moves with the server by uuid and the raw token id of an old bundle is ignored', function () {
    $token = IntegrationToken::factory()->for($this->team)->create(['provider' => 'cloudflare', 'token' => 'cf-tunnel-token', 'capabilities' => ['dns', 'tunnel']]);
    $this->server->settings->forceFill(['cloudflare_tunnel_integration_token_id' => $token->id])->saveQuietly();

    $bundle = $this->exporter->export($this->server);
    expect(data_get($bundle, 'server.settings'))->not->toHaveKey('cloudflare_tunnel_integration_token_id')
        ->and(data_get($bundle, 'server.settings.cloudflare_tunnel_integration_token_uuid'))->toBe($token->uuid)
        ->and(data_get($bundle, 'integration_tokens.0.token'))->toBe('cf-tunnel-token')
        ->and(implode(' ', $bundle['warnings']))->not->toContain('Cloudflare API token');

    $bundle['server']['settings']['cloudflare_tunnel_integration_token_id'] = 999999;
    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();
    $token->delete();

    $result = $this->importer->import($bundle, teamId: $this->team->id);

    $imported = IntegrationToken::where('uuid', $token->uuid)->firstOrFail();
    expect(Server::where('uuid', $result['server_uuid'])->first()->settings->cloudflare_tunnel_integration_token_id)->toBe($imported->id)
        ->and($imported->team_id)->toBe($this->team->id)
        ->and($imported->token)->toBe('cf-tunnel-token');
});

test('the patch check frequency moves with the server and the last patch check result stays on the source', function () {
    $this->server->settings->forceFill([
        'patch_check_frequency' => 'daily',
        'patch_check_result' => ['osId' => 'ubuntu', 'package_manager' => 'apt', 'total_updates' => 0, 'updates' => []],
        'patch_check_error' => 'old error',
        'patch_checked_at' => now(),
        'is_auto_security_updates_enabled' => true,
        'auto_security_updates_time' => '04:30',
    ])->saveQuietly();

    $bundle = $this->exporter->export($this->server);
    expect(data_get($bundle, 'server.settings'))->not->toHaveKeys(['patch_check_result', 'patch_check_error', 'patch_checked_at']);

    $bundle['server']['settings']['patch_check_result'] = ['osId' => 'tampered'];
    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();

    $result = $this->importer->import($bundle, teamId: $this->team->id);

    $settings = Server::where('uuid', $result['server_uuid'])->first()->settings;
    expect($settings->patch_check_frequency)->toBe('daily')
        ->and($settings->is_auto_security_updates_enabled)->toBeTrue()
        ->and($settings->auto_security_updates_time)->toBe('04:30')
        ->and($settings->patch_check_result)->toBeNull()
        ->and($settings->patch_checked_at)->toBeNull();
});

test('a transfer back replaces the archive of the same team in the import transaction', function () {
    // The claim restarts Sentinel with its new token; this test is about the resource containers.
    Queue::fake();
    $bundle = $this->exporter->export($this->server);
    $bundle['server']['name'] = 'changed-on-the-other-instance';
    app(ServerTransferClaimer::class)->markTransferred($this->server, targetInstanceUrl: 'https://coolify-b.test');
    $archiveId = $this->server->id;

    expect(collect($this->importer->importChecks($this->server->uuid, $this->server->ip, $this->team->id))->every(fn ($check) => $check['ok']))->toBeTrue();

    $result = $this->importer->import($bundle, teamId: $this->team->id);

    $server = Server::where('uuid', $this->server->uuid)->firstOrFail();
    expect($result['claimed'])->toBeTrue()
        ->and($server->id)->not->toBe($archiveId)
        ->and($server->name)->toBe('changed-on-the-other-instance')
        ->and($server->isTransferredAway())->toBeFalse()
        ->and(Server::withTrashed()->find($archiveId))->toBeNull()
        ->and(Application::where('uuid', $this->application->uuid)->firstOrFail()->destination->server_id)->toBe($server->id);
    Process::assertDidntRun(fn ($process) => str_contains($process->command, 'docker rm') || str_contains($process->command, 'docker stop'));
});

test('an imported server is an archive until this instance claims it', function () {
    Queue::fake();
    $bundle = $this->exporter->export($this->server);
    app(ServerTransferClaimer::class)->markTransferred($this->server, targetInstanceUrl: 'https://coolify-b.test');
    $atClaim = null;
    $this->partialMock(ServerTransferClaimer::class)->shouldReceive('claim')->once()->andReturnUsing(function (Server $server) use (&$atClaim) {
        $atClaim = $server->fresh();

        return [];
    });

    app(ServerTransferImporter::class)->import($bundle, teamId: $this->team->id);

    expect($atClaim->isTransferredAway())->toBeTrue()
        ->and($atClaim->settings->force_disabled)->toBeTruthy()
        ->and(data_get($atClaim->server_metadata, 'transfer.transferred_at'))->toBeNull();
});

test('a transfer back keeps the previews of the archived application', function () {
    Queue::fake();
    $preview = new ApplicationPreview;
    $preview->forceFill([
        'uuid' => 'preview-of-archive',
        'application_id' => $this->application->id,
        'pull_request_id' => 7,
        'pull_request_html_url' => '',
        'fqdn' => 'https://pr-7.app.example.com',
    ])->saveQuietly();
    $bundle = $this->exporter->export($this->server);
    app(ServerTransferClaimer::class)->markTransferred($this->server, targetInstanceUrl: 'https://coolify-b.test');

    $this->importer->import($bundle, teamId: $this->team->id);

    $preview = ApplicationPreview::withTrashed()->where('uuid', 'preview-of-archive')->sole();
    expect($preview->trashed())->toBeFalse()
        ->and($preview->fqdn)->toBe('https://pr-7.app.example.com')
        ->and($preview->application->uuid)->toBe($this->application->uuid);
});

test('the import check of a transfer back needs a free server slot, because the archive does not use one', function () {
    config()->set('constants.coolify.self_hosted', false);
    $this->team->update(['custom_server_limit' => 1]);
    app(ServerTransferClaimer::class)->markTransferred($this->server, targetInstanceUrl: 'https://coolify-b.test');
    Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => $this->server->private_key_id, 'ip' => '203.0.113.77']);

    $limitCheck = collect($this->importer->importChecks($this->server->uuid, $this->server->ip, $this->team->id))->firstWhere('field', 'server');

    expect($limitCheck['ok'])->toBeFalse();
});

test('a failed transfer back keeps the archive', function () {
    $bundle = $this->exporter->export($this->server);
    $bundle['projects'][0]['environments'][0]['databases'][] = [
        'type' => 'NotARealDatabaseType', 'uuid' => 'broken-db-uuid', 'attributes' => ['name' => 'broken'], 'destination_uuid' => $this->destination->uuid,
    ];
    app(ServerTransferClaimer::class)->markTransferred($this->server, targetInstanceUrl: 'https://coolify-b.test');

    expect(fn () => $this->importer->import($bundle, teamId: $this->team->id))->toThrow(RuntimeException::class, 'Unsupported database type');

    expect($this->server->fresh()?->isTransferredAway())->toBeTrue()
        ->and(Application::where('uuid', $this->application->uuid)->exists())->toBeTrue();
});

test('the archive of another team is not replaced', function () {
    $bundle = $this->exporter->export($this->server);
    app(ServerTransferClaimer::class)->markTransferred($this->server, targetInstanceUrl: 'https://coolify-b.test');
    $otherTeam = Team::factory()->create();

    expect(fn () => $this->importer->import($bundle, teamId: $otherTeam->id))
        ->toThrow(ValidationException::class, 'Another team of this instance has the archived copy of this server.');

    $uuidCheck = collect($this->importer->importChecks($this->server->uuid, '203.0.113.50', $otherTeam->id))->firstWhere('field', 'server.uuid');
    expect($uuidCheck['message'])->not->toContain($this->server->name);
});

test('import rolls back all created rows when a later resource fails', function () {
    $bundle = $this->exporter->export($this->server);
    $originalServerUuid = $this->server->uuid;

    // Force a failure after private keys / server would have been created.
    $bundle['projects'][0]['environments'][0]['databases'][] = [
        'type' => 'NotARealDatabaseType',
        'uuid' => 'broken-db-uuid',
        'attributes' => ['name' => 'broken'],
        'destination_uuid' => $this->destination->uuid,
    ];

    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();
    $this->privateKey->delete();

    expect(fn () => $this->importer->import(
        $bundle,
        teamId: $this->team->id,
        dryRun: false,
        preserveUuids: true,
        adoptMode: true,
    ))->toThrow(RuntimeException::class, 'Unsupported database type');

    expect(Server::where('uuid', $originalServerUuid)->exists())->toBeFalse()
        ->and(PrivateKey::where('uuid', data_get($bundle, 'private_key.uuid'))->exists())->toBeFalse()
        ->and(Application::where('uuid', data_get($bundle, 'projects.0.environments.0.applications.0.uuid'))->exists())->toBeFalse();
});

test('import fails on invalid schema', function () {
    $this->importer->import(['schema_version' => 1], teamId: $this->team->id);
})->throws(ValidationException::class);

test('import reuses existing private key fingerprint on same team', function () {
    $bundle = $this->exporter->export($this->server);
    $originalKeyId = $this->privateKey->id;

    // Free the IP without deleting the key.
    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();

    $result = $this->importer->import($bundle, teamId: $this->team->id);

    $server = Server::where('uuid', $result['server_uuid'])->first();
    expect($server->private_key_id)->toBe($originalKeyId);
});

test('import into another team creates its own key when the same key exists in a different team', function () {
    $bundle = $this->exporter->export($this->server);
    $sourceKeyId = $this->privateKey->id;
    $targetTeam = Team::factory()->create();

    // Free the IP without deleting the source team's key.
    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();

    $result = $this->importer->import($bundle, teamId: $targetTeam->id);

    $server = Server::where('uuid', $result['server_uuid'])->first();
    expect($server->team_id)->toBe($targetTeam->id)
        ->and($server->private_key_id)->not->toBe($sourceKeyId)
        ->and($server->privateKey->team_id)->toBe($targetTeam->id)
        ->and($server->privateKey->fingerprint)->toBe($this->privateKey->fingerprint)
        ->and(PrivateKey::whereKey($sourceKeyId)->where('team_id', $this->team->id)->exists())->toBeTrue();
});

test('a server with a weak legacy key moves, and the export warns to rotate the key', function () {
    $weakKey = (string) RSA::createKey(1024)->toString('PKCS1');
    $this->privateKey->private_key = $weakKey;
    $this->privateKey->saveQuietly();
    $bundle = $this->exporter->export($this->server->refresh());
    $targetTeam = Team::factory()->create();

    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();

    $result = $this->importer->import($bundle, teamId: $targetTeam->id);

    $server = Server::where('uuid', $result['server_uuid'])->first();
    expect($server->privateKey->team_id)->toBe($targetTeam->id)
        ->and($server->privateKey->private_key)->toBe(formatPrivateKey($weakKey))
        ->and(implode(' ', $bundle['warnings']))->toContain('SSH key transfer-key: RSA keys must have at least 2048 bits.')
        ->and(collect(app(TransferFinishChecklist::class)->of($server)['items'])->firstWhere('type', 'previous_ssh_key')['hint'])
        ->toContain('The key is also weak: RSA keys must have at least 2048 bits.');
});

test('system-wide github apps are not exported and re-link on import by uuid', function () {
    $systemWide = new GithubApp;
    $systemWide->forceFill([
        'name' => 'System Public GitHub',
        'api_url' => 'https://api.github.com',
        'html_url' => 'https://github.com',
        'is_public' => true,
        'is_system_wide' => true,
        'team_id' => $this->team->id,
    ]);
    $systemWide->uuid = 'system-github-public';
    $systemWide->save();

    $teamApp = new GithubApp;
    $teamApp->forceFill([
        'name' => 'Team GitHub App',
        'api_url' => 'https://api.github.com',
        'html_url' => 'https://github.com',
        'is_public' => false,
        'is_system_wide' => false,
        'team_id' => $this->team->id,
        'app_id' => 12345,
        'installation_id' => 67890,
        'installation_account' => 'acme-installation',
        'client_id' => 'Iv1.test',
        'client_secret' => 'secret',
        'webhook_secret' => 'hook',
    ]);
    $teamApp->uuid = 'team-github-app';
    $teamApp->save();

    $this->application->source_type = GithubApp::class;
    $this->application->source_id = $systemWide->id;
    $this->application->save();

    $otherApp = Application::factory()->create([
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'name' => 'team-source-app',
        'git_repository' => 'https://github.com/example/private',
        'git_branch' => 'main',
        'build_pack' => 'nixpacks',
        'ports_exposes' => '3000',
        'source_type' => GithubApp::class,
        'source_id' => $teamApp->id,
    ]);

    $bundle = $this->exporter->export($this->server);

    expect($bundle['github_apps'])->toHaveCount(1)
        ->and($bundle['github_apps'][0]['uuid'])->toBe('team-github-app')
        ->and(collect($bundle['warnings'])->implode(' '))->toContain('system-wide GitHub App');

    $appSources = collect($bundle['projects'][0]['environments'][0]['applications'])
        ->mapWithKeys(fn ($a) => [$a['attributes']['name'] => $a['source'] ?? null]);

    expect($appSources['my-app'])->toMatchArray(['type' => 'github_app', 'uuid' => 'system-github-public'])
        ->and($appSources['team-source-app'])->toMatchArray(['type' => 'github_app', 'uuid' => 'team-github-app']);

    // Free server IP / apps for import into same DB.
    $this->service->forceDelete();
    $otherApp->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();
    $this->privateKey->delete();
    GithubApp::where('uuid', 'team-github-app')->delete();
    // Simulate target instance already having the same system-wide app UUID.
    $systemWide->delete();

    $targetTeam = Team::factory()->create();
    $targetSystemWide = new GithubApp;
    $targetSystemWide->forceFill([
        'name' => 'System Public GitHub',
        'api_url' => 'https://api.github.com',
        'html_url' => 'https://github.com',
        'is_public' => true,
        'is_system_wide' => true,
        'team_id' => $targetTeam->id,
    ]);
    $targetSystemWide->uuid = 'system-github-public';
    $targetSystemWide->save();

    $result = $this->importer->import($bundle, teamId: $targetTeam->id, preserveUuids: true, adoptMode: true);

    expect($result['created']['github_apps'])->toBe(1);

    $importedSystem = Application::where('name', 'my-app')->first();
    $importedTeam = Application::where('name', 'team-source-app')->first();
    $importedGhTeam = GithubApp::where('uuid', 'team-github-app')->first();

    expect($importedSystem)->not->toBeNull()
        ->and($importedSystem->source_type)->toBe(GithubApp::class)
        ->and($importedSystem->source_id)->toBe($targetSystemWide->id)
        ->and($importedTeam->source_id)->toBe($importedGhTeam->id)
        ->and($importedGhTeam->is_system_wide)->toBeFalse()
        ->and($importedGhTeam->installation_account)->toBe('acme-installation')
        ->and(GithubApp::where('is_system_wide', true)->where('uuid', 'system-github-public')->count())->toBe(1);
});

test('service nested apps dbs volumes backups and db file storages round-trip', function () {
    $serviceApp = new ServiceApplication;
    $serviceApp->forceFill([
        'service_id' => $this->service->id,
        'name' => 'whoami',
        'human_name' => 'Whoami',
        'description' => 'demo nested app',
        'fqdn' => 'https://whoami.example.com',
        'domain_endpoints' => ['https://whoami.example.com' => 'web'],
        'ports' => '80:80',
        'exposes' => '80',
        'image' => 'traefik/whoami:latest',
        'exclude_from_status' => false,
        'required_fqdn' => true,
        'is_log_drain_enabled' => true,
        'is_gzip_enabled' => false,
        'is_stripprefix_enabled' => false,
        'is_force_https_enabled' => false,
        'status' => 'running:healthy',
    ]);
    $serviceApp->uuid = 'svc-app-whoami';
    $serviceApp->save();

    EnvironmentVariable::withoutEvents(function () use ($serviceApp) {
        $env = new EnvironmentVariable;
        $env->forceFill([
            'key' => 'WHOAMI_NAME',
            'value' => 'nested-secret',
            'resourceable_type' => ServiceApplication::class,
            'resourceable_id' => $serviceApp->id,
            'is_preview' => false,
            'is_runtime' => true,
            'is_buildtime' => false,
        ]);
        $env->uuid = new_public_id();
        $env->save();
    });

    LocalPersistentVolume::create([
        'name' => 'whoami-data',
        'mount_path' => '/data',
        'host_path' => null,
        'resource_type' => $serviceApp->getMorphClass(),
        'resource_id' => $serviceApp->id,
    ]);
    $serviceAppVolume = LocalPersistentVolume::where('name', 'whoami-data')->firstOrFail();

    LocalFileVolume::withoutEvents(function () use ($serviceApp) {
        $file = new LocalFileVolume;
        $file->forceFill([
            'fs_path' => './config.json',
            'mount_path' => '/app/config.json',
            'content' => '{"nested":true}',
            'is_directory' => false,
            'pending_initialization' => true,
            'compose_status' => LocalFileVolume::COMPOSE_STATUS_DETACHED,
            'resource_type' => $serviceApp->getMorphClass(),
            'resource_id' => $serviceApp->id,
        ]);
        $file->uuid = 'svc-app-file-1';
        $file->save();
    });

    ScheduledVolumeBackup::create([
        'uuid' => 'svc-app-vol-backup',
        'backupable_type' => $serviceAppVolume->getMorphClass(),
        'backupable_id' => $serviceAppVolume->id,
        'team_id' => $this->team->id,
        'frequency' => '0 4 * * *',
        'enabled' => true,
        'save_s3' => false,
        'disable_local_backup' => false,
    ]);

    $serviceDb = new ServiceDatabase;
    $serviceDb->forceFill([
        'service_id' => $this->service->id,
        'name' => 'postgres',
        'human_name' => 'Nested PG',
        'image' => 'postgres:16',
        'ports' => '5432',
        'exposes' => '5432',
        'public_port' => 15432,
        'public_port_timeout' => 30,
        'is_public' => true,
        'custom_type' => 'postgresql',
        'status' => 'running:healthy',
    ]);
    $serviceDb->uuid = 'svc-db-postgres';
    $serviceDb->save();

    LocalPersistentVolume::create([
        'name' => 'svc-pg-data',
        'mount_path' => '/var/lib/postgresql/data',
        'resource_type' => $serviceDb->getMorphClass(),
        'resource_id' => $serviceDb->id,
    ]);

    LocalFileVolume::withoutEvents(function () use ($serviceDb) {
        $file = new LocalFileVolume;
        $file->forceFill([
            'fs_path' => './init.sql',
            'mount_path' => '/docker-entrypoint-initdb.d/init.sql',
            'content' => 'SELECT 1;',
            'is_directory' => false,
            'resource_type' => $serviceDb->getMorphClass(),
            'resource_id' => $serviceDb->id,
        ]);
        $file->uuid = 'svc-db-file-1';
        $file->save();
    });

    $serviceDbBackup = ScheduledDatabaseBackup::create([
        'uuid' => 'svc-db-backup-1',
        'team_id' => $this->team->id,
        'enabled' => true,
        'save_s3' => false,
        'frequency' => '0 3 * * *',
        'databases_to_backup' => 'postgres',
        'database_type' => $serviceDb->getMorphClass(),
        'database_id' => $serviceDb->id,
    ]);

    // Standalone database file storage
    LocalFileVolume::withoutEvents(function () {
        $file = new LocalFileVolume;
        $file->forceFill([
            'fs_path' => './pg-conf.d',
            'mount_path' => '/etc/postgresql/conf.d',
            'content' => null,
            'is_directory' => true,
            'resource_type' => $this->database->getMorphClass(),
            'resource_id' => $this->database->id,
        ]);
        $file->uuid = 'standalone-db-file-1';
        $file->save();
    });

    // Preview + preview volume
    $preview = new ApplicationPreview;
    $preview->forceFill([
        'application_id' => $this->application->id,
        'pull_request_id' => 42,
        'pull_request_html_url' => 'https://github.com/example/app/pull/42',
        'fqdn' => 'https://pr-42.app.example.com',
        'status' => 'running:healthy',
        'git_type' => 'github',
        'keeps_production_values' => true,
        'is_same_repository' => true,
    ]);
    $preview->uuid = 'preview-pr-42';
    $preview->save();

    LocalPersistentVolume::create([
        'name' => 'preview-42-data',
        'mount_path' => '/app/data',
        'resource_type' => $preview->getMorphClass(),
        'resource_id' => $preview->id,
    ]);

    $bundle = $this->exporter->export($this->server);

    $envPayload = $bundle['projects'][0]['environments'][0];
    $servicePayload = $envPayload['services'][0];
    $nestedApp = collect($servicePayload['applications'])->firstWhere('uuid', 'svc-app-whoami');
    $nestedDb = collect($servicePayload['databases'])->firstWhere('uuid', 'svc-db-postgres');
    $appPayload = $envPayload['applications'][0];
    $dbPayload = $envPayload['databases'][0];

    expect($nestedApp)->not->toBeNull()
        ->and($nestedApp['ports'])->toBe('80:80')
        ->and($nestedApp['exposes'])->toBe('80')
        ->and($nestedApp['environment_variables'])->toHaveCount(1)
        ->and($nestedApp['environment_variables'][0]['value'])->toBe('nested-secret')
        ->and($nestedApp['persistent_storages'])->toHaveCount(1)
        ->and($nestedApp['file_storages'])->toHaveCount(1)
        ->and($nestedApp['file_storages'][0]['content'])->toBe('{"nested":true}')
        ->and($nestedDb)->not->toBeNull()
        ->and($nestedDb['public_port'])->toBe(15432)
        ->and($nestedDb['custom_type'])->toBe('postgresql')
        ->and($nestedDb['persistent_storages'])->toHaveCount(1)
        ->and($nestedDb['file_storages'])->toHaveCount(1)
        ->and($nestedDb['scheduled_backups'])->toHaveCount(1)
        ->and($nestedDb['scheduled_backups'][0]['uuid'])->toBe('svc-db-backup-1')
        ->and($dbPayload['file_storages'])->toHaveCount(1)
        ->and($dbPayload['file_storages'][0]['uuid'])->toBe('standalone-db-file-1')
        ->and($appPayload['previews'])->toHaveCount(1)
        ->and($appPayload['previews'][0]['uuid'])->toBe('preview-pr-42')
        ->and($appPayload['previews'][0]['persistent_storages'])->toHaveCount(1)
        ->and(collect($bundle['volume_backups'])->pluck('uuid')->all())->toContain('svc-app-vol-backup');

    $originalServerUuid = $this->server->uuid;
    $originalAppUuid = $this->application->uuid;
    $originalDbUuid = $this->database->uuid;
    $originalServiceUuid = $this->service->uuid;

    // Free server IP / UUIDs for re-import. Clear soft-deleted previews (unique FQDN)
    // without firing remote docker cleanup hooks.
    ApplicationPreview::withoutEvents(function () {
        ApplicationPreview::withTrashed()->get()->each->forceDelete();
    });
    ServiceApplication::withoutEvents(function () {
        ServiceApplication::withTrashed()->get()->each->forceDelete();
    });
    ServiceDatabase::withoutEvents(function () {
        ServiceDatabase::withTrashed()->get()->each->forceDelete();
    });
    DB::table('environment_variables')->delete();
    DB::table('local_file_volumes')->delete();
    DB::table('local_persistent_volumes')->delete();
    DB::table('scheduled_volume_backups')->delete();
    DB::table('scheduled_database_backups')->delete();
    DB::table('scheduled_tasks')->delete();
    DB::table('services')->delete();
    DB::table('applications')->delete();
    DB::table('standalone_postgresqls')->delete();
    DB::table('standalone_dockers')->delete();
    DB::table('servers')->delete();
    $this->privateKey->delete();
    Tag::query()->delete();

    $result = $this->importer->import($bundle, teamId: $this->team->id, preserveUuids: true, adoptMode: true);

    expect($result['created']['services'])->toBe(1)
        ->and($result['server_uuid'])->toBe($originalServerUuid);

    $importedService = Service::where('uuid', $originalServiceUuid)->first();
    expect($importedService)->not->toBeNull();

    $importedSvcApp = ServiceApplication::where('uuid', 'svc-app-whoami')->first();
    expect($importedSvcApp)->not->toBeNull()
        ->and($importedSvcApp->ports)->toBe('80:80')
        ->and($importedSvcApp->domain_endpoints)->toBe(['https://whoami.example.com' => 'web'])
        ->and($importedSvcApp->exposes)->toBe('80')
        ->and((bool) $importedSvcApp->is_gzip_enabled)->toBeFalse()
        ->and((bool) $importedSvcApp->is_stripprefix_enabled)->toBeFalse()
        ->and((bool) $importedSvcApp->is_force_https_enabled)->toBeFalse()
        ->and($importedSvcApp->environment_variables()->where('key', 'WHOAMI_NAME')->first()?->value)->toBe('nested-secret')
        ->and($importedSvcApp->persistentStorages)->toHaveCount(1)
        ->and($importedSvcApp->fileStorages)->toHaveCount(1)
        ->and($importedSvcApp->fileStorages->first()->content)->toBe('{"nested":true}')
        ->and($importedSvcApp->fileStorages->first()->pending_initialization)->toBeTrue()
        ->and($importedSvcApp->fileStorages->first()->compose_status)->toBe(LocalFileVolume::COMPOSE_STATUS_DETACHED);

    $importedSvcDb = ServiceDatabase::where('uuid', 'svc-db-postgres')->first();
    expect($importedSvcDb)->not->toBeNull()
        ->and($importedSvcDb->public_port)->toBe(15432)
        ->and($importedSvcDb->custom_type)->toBe('postgresql')
        ->and($importedSvcDb->persistentStorages)->toHaveCount(1)
        ->and($importedSvcDb->fileStorages)->toHaveCount(1)
        ->and($importedSvcDb->scheduledBackups)->toHaveCount(1)
        ->and($importedSvcDb->scheduledBackups->first()->uuid)->toBe('svc-db-backup-1');

    $importedStandaloneDb = StandalonePostgresql::where('uuid', $originalDbUuid)->first();
    expect($importedStandaloneDb)->not->toBeNull()
        ->and($importedStandaloneDb->fileStorages)->toHaveCount(1)
        ->and($importedStandaloneDb->fileStorages->first()->uuid)->toBe('standalone-db-file-1');

    $importedApp = Application::where('uuid', $originalAppUuid)->first();
    expect($importedApp)->not->toBeNull()
        ->and($importedApp->previews)->toHaveCount(1)
        ->and($importedApp->previews->first()->uuid)->toBe('preview-pr-42')
        ->and($importedApp->previews->first()->keeps_production_values)->toBeTrue()
        ->and($importedApp->previews->first()->is_same_repository)->toBeTrue()
        ->and($importedApp->previews->first()->persistentStorages)->toHaveCount(1);

    $importedVolBackup = ScheduledVolumeBackup::where('uuid', 'svc-app-vol-backup')->first();
    expect($importedVolBackup)->not->toBeNull()
        ->and($importedVolBackup->frequency)->toBe('0 4 * * *')
        ->and((bool) $importedVolBackup->enabled)->toBeTrue();
});

test('export refuses servers with additional destinations', function () {
    $extraDestination = StandaloneDocker::create([
        'name' => 'extra-net',
        'network' => 'extra-net-block',
        'server_id' => $this->server->id,
    ]);

    $this->application->additional_networks()->attach($extraDestination->id, [
        'server_id' => $this->server->id,
        'status' => 'running:healthy',
    ]);

    expect(fn () => $this->exporter->export($this->server))
        ->toThrow(RuntimeException::class, 'additional destinations');
});

test('system-wide gitlab apps are not exported and re-link on import by uuid', function () {
    $systemWide = new GitlabApp;
    $systemWide->forceFill([
        'name' => 'System Public GitLab',
        'api_url' => 'https://gitlab.com/api/v4',
        'html_url' => 'https://gitlab.com',
        'is_public' => true,
        'is_system_wide' => true,
        'team_id' => $this->team->id,
    ]);
    $systemWide->uuid = 'system-gitlab-public';
    $systemWide->save();

    $teamApp = new GitlabApp;
    $teamApp->forceFill([
        'name' => 'Team GitLab App',
        'api_url' => 'https://gitlab.com/api/v4',
        'html_url' => 'https://gitlab.com',
        'is_public' => false,
        'is_system_wide' => false,
        'team_id' => $this->team->id,
        'app_id' => '123',
        'app_secret' => 'secret',
        'oauth_id' => 1,
        'client_id' => 'client',
        'client_secret' => 'csecret',
        'group_name' => 'team',
        'clone_access_token' => 'clone-access',
        'clone_refresh_token' => 'clone-refresh',
        'clone_expires_at' => 1900000000,
    ]);
    $teamApp->uuid = 'team-gitlab-app';
    $teamApp->save();

    $this->application->source_type = GitlabApp::class;
    $this->application->source_id = $systemWide->id;
    $this->application->save();

    Application::factory()->create([
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'name' => 'team-gl-source-app',
        'git_repository' => 'https://gitlab.com/example/private',
        'git_branch' => 'main',
        'build_pack' => 'nixpacks',
        'ports_exposes' => '3000',
        'source_type' => GitlabApp::class,
        'source_id' => $teamApp->id,
    ]);

    $bundle = $this->exporter->export($this->server);

    expect($bundle['gitlab_apps'])->toHaveCount(1)
        ->and($bundle['gitlab_apps'][0]['uuid'])->toBe('team-gitlab-app')
        ->and(collect($bundle['warnings'])->implode(' '))->toContain('system-wide GitLab App');

    $this->service->forceDelete();
    Application::query()->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();
    $this->privateKey->delete();
    GitlabApp::where('uuid', 'team-gitlab-app')->delete();
    $systemWide->delete();

    $targetTeam = Team::factory()->create();
    $targetSystemWide = new GitlabApp;
    $targetSystemWide->forceFill([
        'name' => 'System Public GitLab',
        'api_url' => 'https://gitlab.com/api/v4',
        'html_url' => 'https://gitlab.com',
        'is_public' => true,
        'is_system_wide' => true,
        'team_id' => $targetTeam->id,
    ]);
    $targetSystemWide->uuid = 'system-gitlab-public';
    $targetSystemWide->save();

    $result = $this->importer->import($bundle, teamId: $targetTeam->id, preserveUuids: true, adoptMode: true);

    expect($result['created']['gitlab_apps'])->toBe(1);

    $importedSystem = Application::where('name', 'my-app')->first();
    $importedTeam = Application::where('name', 'team-gl-source-app')->first();
    $importedGlTeam = GitlabApp::where('uuid', 'team-gitlab-app')->first();

    expect($importedSystem)->not->toBeNull()
        ->and($importedSystem->source_type)->toBe(GitlabApp::class)
        ->and($importedSystem->source_id)->toBe($targetSystemWide->id)
        ->and($importedTeam->source_id)->toBe($importedGlTeam->id)
        ->and($importedGlTeam->is_system_wide)->toBeFalse()
        ->and($importedGlTeam->clone_access_token)->toBe('clone-access')
        ->and($importedGlTeam->clone_refresh_token)->toBe('clone-refresh')
        ->and($importedGlTeam->clone_expires_at)->toBe(1900000000)
        ->and(GitlabApp::where('is_system_wide', true)->where('uuid', 'system-gitlab-public')->count())->toBe(1);
});

test('team gitea apps round-trip and the application re-links to the imported app', function () {
    $giteaApp = new GiteaApp;
    $giteaApp->forceFill([
        'name' => 'Team Gitea App',
        'api_url' => 'https://gitea.example.com/api/v1',
        'html_url' => 'https://gitea.example.com',
        'is_public' => false,
        'is_system_wide' => false,
        'team_id' => $this->team->id,
        'client_id' => 'gitea-client',
        'client_secret' => 'gitea-secret',
        'webhook_secret' => 'gitea-webhook-secret',
    ]);
    $giteaApp->uuid = 'team-gitea-app';
    $giteaApp->save();

    $this->application->source_type = GiteaApp::class;
    $this->application->source_id = $giteaApp->id;
    $this->application->save();

    $bundle = $this->exporter->export($this->server);

    expect($bundle['gitea_apps'])->toHaveCount(1)
        ->and($bundle['gitea_apps'][0]['client_secret'])->toBe('gitea-secret')
        ->and(collect($bundle['post_transfer_checklist'])->implode(' '))->toContain('{target_url}/webhooks/source/gitea/redirect');

    $this->service->forceDelete();
    Application::query()->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();
    $this->privateKey->delete();
    $giteaApp->delete();

    $targetTeam = Team::factory()->create();
    $result = $this->importer->import($bundle, teamId: $targetTeam->id, preserveUuids: true, adoptMode: true);

    $imported = GiteaApp::where('uuid', 'team-gitea-app')->first();
    $application = Application::where('name', 'my-app')->first();

    expect($result['created']['gitea_apps'])->toBe(1)
        ->and($imported->team_id)->toBe($targetTeam->id)
        ->and($imported->client_secret)->toBe('gitea-secret')
        ->and($imported->webhook_secret)->toBe('gitea-webhook-secret')
        ->and($application->source_type)->toBe(GiteaApp::class)
        ->and($application->source_id)->toBe($imported->id);
});

test('import rejects unsafe host file paths before saving storage', function () {
    $importFileStorages = new ReflectionMethod(ServerTransferImporter::class, 'importFileStorages');
    $storage = [
        'fs_path' => '/etc/../passwd',
        'mount_path' => '/app/passwd',
        'is_host_file' => true,
    ];

    expect(fn () => $importFileStorages->invoke($this->importer, [$storage], $this->application))
        ->toThrow(Exception::class);
    expect(LocalFileVolume::count())->toBe(0);
});

test('import rejects shell-like file ownership and mode metadata', function (string $field, string $value) {
    $importFileStorages = new ReflectionMethod(ServerTransferImporter::class, 'importFileStorages');
    $storage = [
        'fs_path' => './config.json',
        'mount_path' => '/app/config.json',
        $field => $value,
    ];

    expect(fn () => $importFileStorages->invoke($this->importer, [$storage], $this->application))
        ->toThrow(RuntimeException::class);
    expect(LocalFileVolume::count())->toBe(0);
})->with([
    'owner command' => ['chown', '0:0; id'],
    'mode command' => ['chmod', '600; id'],
    'option mode' => ['chmod', '--reference=/etc/passwd'],
]);

test('transfer keeps the legacy escaping flag and treats old exports as legacy', function () {
    $secret = $this->application->environment_variables()->where('key', 'APP_SECRET')->firstOrFail();
    $secret->uses_legacy_escaping = true;
    $secret->save();

    $bundle = $this->exporter->export($this->server);
    $exported = collect($bundle['projects'][0]['environments'][0]['applications'][0]['environment_variables'])
        ->firstWhere('key', 'APP_SECRET');

    $importEnvVars = new ReflectionMethod($this->importer, 'importEnvVars');
    $importEnvVars->invoke($this->importer, [
        ['key' => 'EXACT_VAR', 'value' => 'a', 'uses_legacy_escaping' => false],
        ['key' => 'OLD_EXPORT_VAR', 'value' => 'b'],
    ], $this->application, false);

    expect($exported['uses_legacy_escaping'])->toBeTrue()
        ->and($this->application->environment_variables()->where('key', 'EXACT_VAR')->first()->uses_legacy_escaping)->toBeFalse()
        ->and($this->application->environment_variables()->where('key', 'OLD_EXPORT_VAR')->first()->uses_legacy_escaping)->toBeTrue();
});

test('transfer keeps the expected healthcheck response text only from a bundle that checks it', function (bool $exportedFlag, ?string $expected) {
    $this->application->forceFill(['health_check_response_text' => 'OK'])->saveQuietly();
    $bundle = $this->exporter->export($this->server);
    $app = &$bundle['projects'][0]['environments'][0]['applications'][0];
    expect($app['checks_health_check_response_text'])->toBeTrue();
    if (! $exportedFlag) {
        // A bundle from a Coolify version whose healthcheck did not check the text.
        unset($app['checks_health_check_response_text']);
    }
    unset($app);
    $originalAppUuid = $this->application->uuid;

    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();
    Tag::query()->delete();
    ScheduledDatabaseBackup::query()->delete();
    ScheduledTask::query()->delete();
    $this->privateKey->delete();

    $this->importer->import($bundle, teamId: $this->team->id, dryRun: false, preserveUuids: true, adoptMode: true);

    expect(Application::where('uuid', $originalAppUuid)->sole()->health_check_response_text)->toBe($expected);
})->with([
    'current bundle' => [true, 'OK'],
    'bundle without the flag' => [false, null],
]);

test('transfer keeps whether a volume ignores the Compose driver options', function (?bool $exported, bool $expected) {
    LocalPersistentVolume::query()->update(['ignores_compose_driver_options' => (bool) $exported]);
    $bundle = $this->exporter->export($this->server);
    $storage = &$bundle['projects'][0]['environments'][0]['applications'][0]['persistent_storages'][0];
    expect($storage['ignores_compose_driver_options'])->toBe((bool) $exported);
    if ($exported === null) {
        // A bundle from a Coolify version without the flag: its volumes were created without driver options.
        unset($storage['ignores_compose_driver_options']);
    }
    unset($storage);
    $originalAppUuid = $this->application->uuid;

    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();
    Tag::query()->delete();
    ScheduledDatabaseBackup::query()->delete();
    ScheduledTask::query()->delete();
    $this->privateKey->delete();

    $this->importer->import($bundle, teamId: $this->team->id, dryRun: false, preserveUuids: true, adoptMode: true);

    expect(Application::where('uuid', $originalAppUuid)->sole()->persistentStorages()->sole()->ignores_compose_driver_options)->toBe($expected);
})->with([
    'existing volume' => [true, true],
    'new volume' => [false, false],
    'bundle without the flag' => [null, true],
]);

test('transfer keeps whether a volume is an existing Docker volume', function () {
    LocalPersistentVolume::query()->where('resource_id', $this->application->id)->update(['is_external' => true]);
    $bundle = $this->exporter->export($this->server);
    $originalAppUuid = $this->application->uuid;

    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();
    Tag::query()->delete();
    ScheduledDatabaseBackup::query()->delete();
    ScheduledTask::query()->delete();
    $this->privateKey->delete();

    $this->importer->import($bundle, teamId: $this->team->id, dryRun: false, preserveUuids: true, adoptMode: true);

    expect(Application::where('uuid', $originalAppUuid)->sole()->persistentStorages()->sole()->is_external)->toBeTrue();
});

test('transfer keeps the link between an application volume and its sqlite database', function () {
    $sqlite = StandaloneSqlite::create([
        'name' => 'app-sqlite',
        'image' => 'peakimages/sqlite:3.55.0-v0.4.0',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
    ]);
    LocalPersistentVolume::create([
        'name' => 'sqlite-data-'.$sqlite->uuid,
        'mount_path' => StandaloneSqlite::DATA_DIRECTORY,
        'standalone_sqlite_id' => $sqlite->id,
        'resource_type' => $this->application->getMorphClass(),
        'resource_id' => $this->application->id,
    ]);
    $bundle = $this->exporter->export($this->server);
    $originalAppName = $this->application->name;

    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $sqlite->forceDelete();
    $this->server->forceDelete();
    Tag::query()->delete();
    ScheduledDatabaseBackup::query()->delete();
    ScheduledTask::query()->delete();
    $this->privateKey->delete();

    $this->importer->import($bundle, teamId: $this->team->id, dryRun: false, preserveUuids: false, adoptMode: false);

    $importedSqlite = StandaloneSqlite::where('name', 'app-sqlite')->sole();
    $connectedVolume = Application::where('name', $originalAppName)->sole()
        ->persistentStorages()->where('mount_path', StandaloneSqlite::DATA_DIRECTORY)->sole();

    expect($connectedVolume->standalone_sqlite_id)->toBe($importedSqlite->id)
        ->and($connectedVolume->isSharedWithAnotherResource())->toBeTrue()
        ->and($importedSqlite->hasConnectedApplications())->toBeTrue()
        ->and($importedSqlite->persistentStorages()->sole()->isSharedWithAnotherResource())->toBeTrue();
});

test('the databases of a Docker Compose application move with the application and keep their backup schedules', function () {
    $database = ServiceDatabase::create(['name' => 'db', 'image' => 'postgres:16', 'application_id' => $this->application->id]);
    $removedDatabase = ServiceDatabase::create(['name' => 'old-db', 'image' => 'mysql:8', 'application_id' => $this->application->id]);
    $removedDatabase->forceFill(['is_removed_from_compose' => true])->save();
    ScheduledDatabaseBackup::create([
        'uuid' => 'app-db-backup-1',
        'team_id' => $this->team->id,
        'enabled' => true,
        'save_s3' => false,
        'frequency' => '0 5 * * *',
        'databases_to_backup' => 'app',
        'database_type' => $database->getMorphClass(),
        'database_id' => $database->id,
    ]);
    $bundle = $this->exporter->export($this->server);
    $originalAppName = $this->application->name;

    ServiceDatabase::withoutEvents(fn () => ServiceDatabase::withTrashed()->get()->each->forceDelete());
    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();
    Tag::query()->delete();
    ScheduledDatabaseBackup::query()->delete();
    ScheduledTask::query()->delete();
    $this->privateKey->delete();

    $this->importer->import($bundle, teamId: $this->team->id, dryRun: false, preserveUuids: false, adoptMode: false);

    $importedApplication = Application::where('name', $originalAppName)->sole();
    $importedDatabase = ServiceDatabase::where('name', 'db')->sole();
    $importedBackup = $importedDatabase->scheduledBackups()->sole();

    expect($importedDatabase->application_id)->toBe($importedApplication->id)
        ->and($importedDatabase->service_id)->toBeNull()
        ->and($importedDatabase->image)->toBe('postgres:16')
        ->and($importedDatabase->is_removed_from_compose)->toBeFalse()
        ->and(ServiceDatabase::where('name', 'old-db')->sole()->is_removed_from_compose)->toBeTrue()
        ->and($importedApplication->databases()->orderBy('name')->pluck('name')->all())->toBe(['db', 'old-db'])
        ->and($importedBackup->frequency)->toBe('0 5 * * *')
        ->and($importedBackup->databases_to_backup)->toBe('app')
        ->and($importedBackup->enabled)->toBeTrue()
        ->and($importedBackup->team_id)->toBe($this->team->id);
});

test('all named secret manager links of applications and databases move with their integration token', function () {
    $token = IntegrationToken::factory()->create([
        'team_id' => $this->team->id,
        'provider' => 'vault',
        'token' => 'vault-root-token',
        'capabilities' => ['secrets'],
    ]);
    $token->syncEnvironmentAccess([$this->application->environment->uuid]);
    $this->application->secretManagerLink()->create(['integration_token_id' => $token->id, 'settings' => ['mount' => 'secret', 'path' => 'app']]);
    $this->application->secretManagerLinks()->create(['name' => 'urls', 'integration_token_id' => $token->id, 'settings' => ['mount' => 'secret', 'path' => 'urls']]);
    $this->database->secretManagerLink()->create(['integration_token_id' => $token->id, 'settings' => ['mount' => 'kv', 'path' => 'db']]);

    $bundle = $this->exporter->export($this->server);

    expect(collect($bundle['warnings'])->filter(fn (string $warning) => str_contains($warning, 'secret manager')))->toBeEmpty()
        ->and($bundle['integration_tokens'])->toHaveCount(1)
        ->and($bundle['integration_tokens'][0]['token'])->toBe('vault-root-token')
        ->and(data_get($bundle, 'projects.0.environments.0.databases.0.secret_manager_links.0.integration_token_uuid'))->toBe($token->uuid)
        ->and(data_get($bundle, 'projects.0.environments.0.applications.0.secret_manager_links.*.name'))->toBe(['default', 'urls']);

    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();
    Tag::query()->delete();
    ScheduledDatabaseBackup::query()->delete();
    ScheduledTask::query()->delete();
    $this->privateKey->delete();
    $token->delete();

    // Bundles of older instances have one `secret_manager_link` per resource.
    $databaseLinks = data_get($bundle, 'projects.0.environments.0.databases.0.secret_manager_links');
    data_set($bundle, 'projects.0.environments.0.databases.0.secret_manager_link', Arr::except($databaseLinks[0], 'name'));
    Arr::forget($bundle, 'projects.0.environments.0.databases.0.secret_manager_links');

    $this->importer->import($bundle, teamId: $this->team->id, dryRun: false, preserveUuids: true, adoptMode: true);

    $imported = IntegrationToken::where('uuid', $token->uuid)->where('team_id', $this->team->id)->firstOrFail();
    $application = Application::where('uuid', $this->application->uuid)->firstOrFail();
    $database = StandalonePostgresql::where('uuid', $this->database->uuid)->firstOrFail();
    expect($imported->token)->toBe('vault-root-token')
        ->and($imported->restrict_to_environments)->toBeTrue()
        ->and($imported->environments()->pluck('environments.id')->all())->toBe([$application->environment_id])
        ->and($application->secretManagerLink->integration_token_id)->toBe($imported->id)
        ->and($application->secretManagerLink->settings)->toBe(['mount' => 'secret', 'path' => 'app'])
        ->and($application->secretManagerLinkNamed('urls')->first()?->integration_token_id)->toBe($imported->id)
        ->and($application->secretManagerLinkNamed('urls')->first()?->settings)->toBe(['mount' => 'secret', 'path' => 'urls'])
        ->and($application->secretManagerLinks()->count())->toBe(2)
        ->and($database->secretManagerLink->integration_token_id)->toBe($imported->id)
        ->and($database->secretManagerLink->settings)->toBe(['mount' => 'kv', 'path' => 'db']);
});

/**
 * Moves two servers that use one restricted secret manager token to another team, one after the other.
 * The second server has a linked application in each given environment.
 *
 * @param  list<Environment>  $secondServerEnvironments
 * @param  (Closure(IntegrationToken): void)|null  $betweenTransfers
 * @return array{token: IntegrationToken, warnings: list<string>}
 */
function transferTwoServersWithRestrictedToken(object $test, array $secondServerEnvironments, ?Closure $betweenTransfers = null): array
{
    $token = IntegrationToken::factory()->create(['team_id' => $test->team->id, 'provider' => 'vault', 'capabilities' => ['secrets']]);
    $token->syncEnvironmentAccess(collect([$test->environment, ...$secondServerEnvironments])->pluck('uuid')->unique()->values()->all());
    $test->application->secretManagerLink()->create(['integration_token_id' => $token->id, 'settings' => ['mount' => 'secret', 'path' => 'first']]);

    $secondServer = Server::factory()->create(['team_id' => $test->team->id, 'private_key_id' => $test->privateKey->id, 'ip' => '10.55.0.11']);
    $destination = StandaloneDocker::where('server_id', $secondServer->id)->firstOrFail();
    $applications = collect($secondServerEnvironments)->map(function (Environment $environment) use ($destination, $token) {
        $application = Application::factory()->create([
            'environment_id' => $environment->id,
            'destination_id' => $destination->id,
            'destination_type' => $destination->getMorphClass(),
            'name' => "second-{$environment->name}",
        ]);
        $application->secretManagerLink()->create(['integration_token_id' => $token->id, 'settings' => ['mount' => 'secret', 'path' => $environment->name]]);

        return $application;
    });

    $firstBundle = $test->exporter->export($test->server);
    $secondBundle = $test->exporter->export($secondServer);

    $applications->each->forceDelete();
    removeTransferSourceResources($test);
    $secondServer->forceDelete();
    Project::where('team_id', $test->team->id)->get()->each->delete();
    $token->delete();

    $target = Team::factory()->create();
    $test->importer->import($firstBundle, teamId: $target->id);
    $imported = IntegrationToken::where('team_id', $target->id)->sole();
    if ($betweenTransfers) {
        $betweenTransfers($imported);
    }
    $result = $test->importer->import($secondBundle, teamId: $target->id);

    return ['token' => IntegrationToken::where('team_id', $target->id)->sole(), 'warnings' => $result['warnings']];
}

test('a second transfer gives a reused restricted token access to the environments that it creates', function () {
    $project = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'Second Project']);
    $production = $project->environments()->sole();
    $staging = Environment::factory()->create(['project_id' => $project->id, 'name' => 'staging']);

    ['token' => $token, 'warnings' => $warnings] = transferTwoServersWithRestrictedToken($this, [$production, $staging]);

    expect($token->restrict_to_environments)->toBeTrue()
        ->and($token->environments()->pluck('uuid')->sort()->values()->all())
        ->toBe(collect([$this->environment->uuid, $production->uuid, $staging->uuid])->sort()->values()->all())
        ->and(Application::where('name', 'second-production')->sole()->secretManagerLink?->settings)->toBe(['mount' => 'secret', 'path' => 'production'])
        ->and(Application::where('name', 'second-staging')->sole()->secretManagerLink?->settings)->toBe(['mount' => 'secret', 'path' => 'staging'])
        ->and(collect($warnings)->filter(fn (string $warning) => str_contains($warning, 'secret manager')))->toBeEmpty();
});

test('a second transfer does not give a reused token access again to an environment that the target already has', function () {
    ['token' => $token, 'warnings' => $warnings] = transferTwoServersWithRestrictedToken(
        $this,
        [$this->environment],
        fn (IntegrationToken $token) => $token->syncEnvironmentAccess([]),
    );

    $application = Application::where('name', "second-{$this->environment->name}")->sole();
    expect($application->environment->uuid)->toBe($this->environment->uuid)
        ->and($token->restrict_to_environments)->toBeTrue()
        ->and($token->environments()->count())->toBe(0)
        ->and($application->secretManagerLink)->toBeNull()
        ->and($warnings)->toContain("Application {$application->name}: a secret manager token is unavailable in the destination environment.");
});

test('transfer keeps the Traefik certificate resolver of applications and service applications', function () {
    $this->application->settings->update(['traefik_certificate_resolver' => 'none']);
    $serviceApp = new ServiceApplication;
    $serviceApp->forceFill([
        'service_id' => $this->service->id,
        'name' => 'whoami',
        'fqdn' => 'https://whoami.example.com',
        'image' => 'traefik/whoami:latest',
        'traefik_certificate_resolver' => 'cloudflare',
        'status' => 'running:healthy',
    ]);
    $serviceApp->uuid = 'svc-app-resolver';
    $serviceApp->save();
    $originalAppUuid = $this->application->uuid;

    $bundle = $this->exporter->export($this->server);

    ServiceApplication::withoutEvents(function () {
        ServiceApplication::withTrashed()->get()->each->forceDelete();
    });
    DB::table('environment_variables')->delete();
    DB::table('local_persistent_volumes')->delete();
    DB::table('scheduled_database_backups')->delete();
    DB::table('scheduled_tasks')->delete();
    DB::table('services')->delete();
    DB::table('applications')->delete();
    DB::table('standalone_postgresqls')->delete();
    DB::table('standalone_dockers')->delete();
    DB::table('servers')->delete();
    $this->privateKey->delete();
    Tag::query()->delete();

    $this->importer->import($bundle, teamId: $this->team->id, preserveUuids: true, adoptMode: true);

    expect(Application::where('uuid', $originalAppUuid)->firstOrFail()->settings->traefik_certificate_resolver)->toBe('none')
        ->and(ServiceApplication::where('uuid', 'svc-app-resolver')->firstOrFail()->traefik_certificate_resolver)->toBe('cloudflare');
});

test('transfer keeps the build secrets setting and the dismissed recommendations of an application', function () {
    $this->application->settings->update([
        'use_build_secrets' => false,
        'dismissed_recommendations' => ['use-build-secrets'],
    ]);
    $bundle = $this->exporter->export($this->server->fresh());

    removeTransferSourceResources($this);
    $this->importer->import($bundle, teamId: Team::factory()->create()->id);

    $settings = Application::where('uuid', $this->application->uuid)->sole()->settings;
    expect($settings->use_build_secrets)->toBeFalse()
        ->and($settings->dismissed_recommendations)->toBe(['use-build-secrets']);
});

test('transfer keeps a removed service application domain removed', function () {
    $serviceApp = new ServiceApplication;
    $serviceApp->forceFill([
        'service_id' => $this->service->id,
        'name' => 'internal',
        'fqdn' => 'https://internal.example.com',
        'image' => 'traefik/whoami:latest',
    ]);
    $serviceApp->uuid = 'svc-app-removed-domain';
    $serviceApp->save();
    $serviceApp->update(['fqdn' => null]);

    $bundle = $this->exporter->export($this->server);

    ServiceApplication::withoutEvents(function () {
        ServiceApplication::withTrashed()->get()->each->forceDelete();
    });
    DB::table('environment_variables')->delete();
    DB::table('local_persistent_volumes')->delete();
    DB::table('scheduled_database_backups')->delete();
    DB::table('scheduled_tasks')->delete();
    DB::table('services')->delete();
    DB::table('applications')->delete();
    DB::table('standalone_postgresqls')->delete();
    DB::table('standalone_dockers')->delete();
    DB::table('servers')->delete();
    $this->privateKey->delete();
    Tag::query()->delete();

    $this->importer->import($bundle, teamId: $this->team->id, preserveUuids: true, adoptMode: true);

    $imported = ServiceApplication::where('uuid', 'svc-app-removed-domain')->firstOrFail();
    expect($imported->fqdn)->toBeNull()
        ->and($imported->is_domain_removed)->toBeTrue();
});

test('transfer keeps the cloud provider instance id of the server', function () {
    $this->server->forceFill(['hetzner_server_id' => 4242, 'vultr_instance_id' => 'vultr-7'])->save();
    $bundle = $this->exporter->export($this->server->fresh());

    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();

    $result = $this->importer->import($bundle, teamId: $this->team->id);

    $server = Server::where('uuid', $result['server_uuid'])->sole();
    expect((int) $server->hetzner_server_id)->toBe(4242)
        ->and($server->vultr_instance_id)->toBe('vultr-7');
});

test('adopt mode stops the import when a resource uuid is already used', function () {
    $bundle = $this->exporter->export($this->server);
    $appUuid = $this->application->uuid;

    // The server is gone, but the application row still holds its UUID on this instance.
    $this->service->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();

    expect(fn () => $this->importer->import($bundle, teamId: $this->team->id, adoptMode: true))
        ->toThrow(ValidationException::class, "The application UUID {$appUuid} cannot be used on this instance.");

    expect(Server::where('uuid', $bundle['server']['uuid'])->exists())->toBeFalse();
});

test('import rejects a database model class that is not a supported database type', function () {
    $bundle = $this->exporter->export($this->server);
    $bundle['projects'][0]['environments'][0]['databases'][] = [
        'type' => 'Unknown',
        'model' => Application::class,
        'uuid' => 'not-a-database',
        'attributes' => ['name' => 'not-a-database'],
        'destination_uuid' => $this->destination->uuid,
    ];

    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();

    expect(fn () => $this->importer->import($bundle, teamId: $this->team->id))
        ->toThrow(RuntimeException::class, 'Unsupported database type');

    expect(Application::where('uuid', 'not-a-database')->exists())->toBeFalse();
});

test('import rejects unsafe server connection fields', function (string $field, mixed $value) {
    $bundle = $this->exporter->export($this->server);
    $bundle['server'][$field] = $value;

    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();

    expect(fn () => $this->importer->import($bundle, teamId: $this->team->id))
        ->toThrow(ValidationException::class);
})->with([
    'ip with shell characters' => ['ip', '10.0.0.1;reboot'],
    'user with shell characters' => ['user', 'root$(id)'],
    'port out of range' => ['port', 70000],
]);

test('export refuses credentials of another team', function () {
    $otherKey = PrivateKey::factory()->create(['team_id' => Team::factory()->create()->id]);
    $this->application->forceFill(['private_key_id' => $otherKey->id])->save();

    expect(fn () => $this->exporter->export($this->server))
        ->toThrow(RuntimeException::class, 'does not belong to the server team');
});

test('a transferred server keeps its default redirect file, because the same Traefik keeps running', function (string $version) {
    $this->application->forceFill(['fqdn' => 'https://app.example.com'])->saveQuietly();
    $this->server->forceFill(['detected_traefik_version' => $version])->saveQuietly();
    $source = $this->server->fresh();
    $source->proxy->set('type', 'TRAEFIK');
    $source->proxy->set('unknown_host_status', 404);
    $source->proxy->set('default_redirect_hash', md5($source->defaultRedirectConfiguration()));
    $source->save();
    $file = $source->defaultRedirectConfiguration();

    $bundle = $this->exporter->export($source->fresh());
    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();
    $result = $this->importer->import($bundle, teamId: $this->team->id);

    $server = Server::where('uuid', $result['server_uuid'])->sole();
    expect($server->defaultRedirectConfiguration())->toBe($file)
        ->and($server->claimOutdatedDefaultRedirectRefresh())->toBeNull();
})->with(['Traefik 2' => 'v2.11.2', 'Traefik 3' => '3.6.1']);

test('the bundle rejects a Traefik version that is not a version', function () {
    $bundle = $this->exporter->export($this->server->fresh());
    $bundle['server']['detected_traefik_version'] = "3.6\n<b>";

    expect(ServerTransferBundle::validate($bundle)['errors'])->toContain('The server.detected_traefik_version field format is invalid.');
});

test('transfer keeps maintenance mode, the server error page and swarm cluster, environment variable flags and Compose service scope, the Coolify default variables switch, and the production values in previews switch and copies', function () {
    $this->application->forceFill(['is_maintenance_enabled' => true, 'maintenance_page' => '<h1>App down</h1>'])->saveQuietly();
    $this->service->forceFill(['is_maintenance_enabled' => true, 'maintenance_page' => '<h1>Service down</h1>', 'include_coolify_default_variables' => false])->saveQuietly();
    $this->application->settings->forceFill(['include_coolify_default_variables' => false, 'use_production_values_in_previews' => false])->saveQuietly();
    $this->database->forceFill(['include_coolify_default_variables' => false])->saveQuietly();
    $this->server->forceFill(['proxy_error_page' => '<h1>Proxy error</h1>', 'swarm_cluster' => 7])->saveQuietly();
    EnvironmentVariable::withoutEvents(function () {
        $env = new EnvironmentVariable;
        $env->forceFill([
            'key' => 'COMPOSE_NULL',
            'value' => null,
            'preserve_compose_null' => true,
            'compose_services' => ['web', 'worker'],
            'version' => '4.0.0-beta.400',
            'resourceable_type' => Application::class,
            'resourceable_id' => $this->application->id,
        ]);
        $env->uuid = new_public_id();
        $env->save();
        $copy = new EnvironmentVariable;
        $copy->forceFill([
            'key' => 'COPIED_SECRET',
            'value' => 'old-secret',
            'is_preview' => true,
            'is_production_value_copy' => true,
            'resourceable_type' => Application::class,
            'resourceable_id' => $this->application->id,
        ]);
        $copy->uuid = new_public_id();
        $copy->save();
    });
    $appUuid = $this->application->uuid;
    $serviceUuid = $this->service->uuid;
    $databaseClass = $this->database::class;
    $databaseUuid = $this->database->uuid;

    $bundle = $this->exporter->export($this->server->fresh());

    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();

    $result = $this->importer->import($bundle, teamId: $this->team->id);

    $server = Server::where('uuid', $result['server_uuid'])->sole();
    $application = Application::where('uuid', $appUuid)->sole();
    $service = Service::where('uuid', $serviceUuid)->sole();
    $variable = $application->environment_variables()->where('key', 'COMPOSE_NULL')->sole();
    expect($application->is_maintenance_enabled)->toBeTrue()
        ->and($application->maintenance_page)->toBe('<h1>App down</h1>')
        ->and($service->is_maintenance_enabled)->toBeTrue()
        ->and($service->maintenance_page)->toBe('<h1>Service down</h1>')
        ->and($server->proxy_error_page)->toBe('<h1>Proxy error</h1>')
        ->and((int) $server->swarm_cluster)->toBe(7)
        ->and($variable->preserve_compose_null)->toBeTrue()
        ->and($variable->compose_services)->toBe(['web', 'worker'])
        ->and($variable->value)->toBeNull()
        ->and($variable->version)->toBe('4.0.0-beta.400')
        ->and($application->environment_variables_preview()->where('key', 'COPIED_SECRET')->sole()->is_production_value_copy)->toBeTrue()
        ->and($application->settings->include_coolify_default_variables)->toBeFalse()
        ->and($application->settings->use_production_values_in_previews)->toBeFalse()
        ->and($service->include_coolify_default_variables)->toBeFalse()
        ->and($databaseClass::where('uuid', $databaseUuid)->sole()->include_coolify_default_variables)->toBeFalse();
});

test('transfer keeps preview, backup, GitHub App runner fields and canvas positions when uuids change', function () {
    $githubApp = new GithubApp;
    $githubApp->forceFill([
        'name' => 'Runner App',
        'api_url' => 'https://api.github.com',
        'html_url' => 'https://github.com',
        'team_id' => $this->team->id,
        'organization' => 'acme',
        'organization_self_hosted_runners' => 'write',
        'actions' => 'read',
        'deployments' => 'write',
        'webhook_events' => ['workflow_job', 'push'],
        'runner_group_id' => 12,
    ]);
    $githubApp->uuid = 'runner-github-app';
    $githubApp->save();
    $this->application->forceFill(['source_type' => GithubApp::class, 'source_id' => $githubApp->id])->saveQuietly();

    $preview = new ApplicationPreview;
    $preview->forceFill([
        'application_id' => $this->application->id,
        'pull_request_id' => 7,
        'pull_request_html_url' => 'https://github.com/example/app/pull/7',
        'fqdn' => 'https://pr-7.app.example.com',
        'domain_port_overrides' => ['https://pr-7.app.example.com' => 8080],
        'max_restart_count' => 5,
    ]);
    $preview->uuid = 'preview-pr-7';
    $preview->saveQuietly();

    $this->backup->update(['missing_backup_notification_days' => 3]);
    ScheduledVolumeBackup::create([
        'backupable_type' => LocalPersistentVolume::class,
        'backupable_id' => $this->application->persistentStorages()->sole()->id,
        'team_id' => $this->team->id,
        'frequency' => '0 4 * * *',
        'missing_backup_notification_days' => 2,
    ]);

    $this->environment->forceFill(['canvas_positions' => [
        $this->application->uuid => ['x' => 10, 'y' => -20],
        $this->database->uuid => ['x' => 300, 'y' => 40],
        'resource-on-another-server' => ['x' => 1, 'y' => 1],
    ]])->save();

    $bundle = $this->exporter->export($this->server);

    expect($bundle['projects'][0]['environments'][0]['canvas_positions'])->toHaveCount(2);

    ApplicationPreview::withoutEvents(fn () => ApplicationPreview::withTrashed()->get()->each->forceDelete());
    DB::table('scheduled_volume_backups')->delete();
    DB::table('scheduled_database_backups')->delete();
    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();
    GithubApp::where('uuid', 'runner-github-app')->delete();

    $this->importer->import($bundle, teamId: $this->team->id, preserveUuids: false, adoptMode: false);

    $application = Application::where('name', 'my-app')->sole();
    $database = StandalonePostgresql::where('name', 'app-db')->sole();
    $importedPreview = $application->previews()->sole();
    $importedGithubApp = $application->source;
    expect($importedPreview->domain_port_overrides)->toBe(['https://pr-7.app.example.com' => 8080])
        ->and($importedPreview->max_restart_count)->toBe(5)
        ->and(ScheduledDatabaseBackup::where('database_id', $database->id)->sole()->missing_backup_notification_days)->toBe(3)
        ->and(ScheduledVolumeBackup::sole()->missing_backup_notification_days)->toBe(2)
        ->and($importedGithubApp)->toBeInstanceOf(GithubApp::class)
        ->and($importedGithubApp->organization_self_hosted_runners)->toBe('write')
        ->and($importedGithubApp->actions)->toBe('read')
        ->and($importedGithubApp->deployments)->toBe('write')
        ->and($importedGithubApp->webhook_events)->toBe(['workflow_job', 'push'])
        ->and($importedGithubApp->runner_group_id)->toBe(12)
        ->and($application->uuid)->not->toBe($this->application->uuid)
        ->and($application->environment->canvas_positions)->toBe([
            $application->uuid => ['x' => 10, 'y' => -20],
            $database->uuid => ['x' => 300, 'y' => 40],
        ]);
});

test('transfer creates the referenced team shared variables in the target team', function () {
    $this->application->environment_variables()->where('key', 'APP_SECRET')->sole()->update(['value' => 'Bearer {{team.API_TOKEN}}']);
    EnvironmentVariable::withoutEvents(function () {
        $env = new EnvironmentVariable;
        $env->forceFill([
            'key' => 'SERVICE_URL',
            'value' => '{{ team.SERVICE_HOST }}/api',
            'resourceable_type' => Service::class,
            'resourceable_id' => $this->service->id,
        ]);
        $env->uuid = new_public_id();
        $env->save();
    });
    foreach (['API_TOKEN' => 'team-secret', 'SERVICE_HOST' => 'https://svc.example.com', 'UNUSED' => 'not-referenced'] as $key => $value) {
        SharedEnvironmentVariable::create(['key' => $key, 'value' => $value, 'type' => 'team', 'team_id' => $this->team->id, 'is_literal' => true]);
    }

    $bundle = $this->exporter->export($this->server);

    expect(collect($bundle['shared_environment_variables']['team'])->pluck('key')->sort()->values()->all())->toBe(['API_TOKEN', 'SERVICE_HOST']);

    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();
    $targetTeam = Team::factory()->create();

    $this->importer->import($bundle, teamId: $targetTeam->id);

    $teamVariables = SharedEnvironmentVariable::where('type', 'team')->where('team_id', $targetTeam->id)->get()->keyBy('key');
    expect($teamVariables->keys()->sort()->values()->all())->toBe(['API_TOKEN', 'SERVICE_HOST'])
        ->and($teamVariables['API_TOKEN']->value)->toBe('team-secret')
        ->and((bool) $teamVariables['API_TOKEN']->is_literal)->toBeTrue()
        ->and($teamVariables['SERVICE_HOST']->value)->toBe('https://svc.example.com');
});

test('transfer keeps the value of a team shared variable that already exists in the target team and warns', function () {
    $this->application->environment_variables()->where('key', 'APP_SECRET')->sole()->update(['value' => '{{team.API_TOKEN}}']);
    $variable = SharedEnvironmentVariable::create(['key' => 'API_TOKEN', 'value' => 'source-value', 'type' => 'team', 'team_id' => $this->team->id]);

    $bundle = $this->exporter->export($this->server);
    $variable->update(['value' => 'target-value']);

    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();

    $result = $this->importer->import($bundle, teamId: $this->team->id);

    expect(SharedEnvironmentVariable::where('type', 'team')->where('team_id', $this->team->id)->sole()->value)->toBe('target-value')
        ->and(collect($result['warnings'])->filter(fn (string $warning) => str_contains($warning, 'API_TOKEN')))->toHaveCount(1);
});

test('import warns when the git source, private key or S3 storage of a resource cannot be found', function () {
    $githubApp = new GithubApp;
    $githubApp->forceFill([
        'name' => 'Team GitHub App',
        'api_url' => 'https://api.github.com',
        'html_url' => 'https://github.com',
        'team_id' => $this->team->id,
    ]);
    $githubApp->uuid = 'missing-github-app';
    $githubApp->save();
    $deployKey = PrivateKey::factory()->create([
        'team_id' => $this->team->id,
        'name' => 'deploy-key',
        'private_key' => PrivateKey::generateNewKeyPair('ed25519')['private_key'],
    ]);
    $this->application->forceFill([
        'source_type' => GithubApp::class,
        'source_id' => $githubApp->id,
        'private_key_id' => $deployKey->id,
    ])->saveQuietly();
    $storage = S3Storage::create([
        'name' => 'Backups',
        'region' => 'us-east-1',
        'key' => 'key',
        'secret' => 'secret',
        'bucket' => 'bucket',
        'endpoint' => 'https://93.184.216.34',
        'team_id' => $this->team->id,
    ]);
    $this->backup->update(['s3_storage_id' => $storage->id, 'save_s3' => true]);

    $bundle = $this->exporter->export($this->server);
    // The target instance cannot resolve these references.
    $bundle['github_apps'] = [];
    $bundle['s3_storages'] = [];
    $bundle['private_keys'] = collect($bundle['private_keys'])->reject(fn (array $key) => $key['uuid'] === $deployKey->uuid)->values()->all();

    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();

    $result = $this->importer->import($bundle, teamId: Team::factory()->create()->id);

    expect($result['warnings'])->toContain('Application my-app: its GitHub App was not found on this instance; set the source again.')
        ->and($result['warnings'])->toContain('Application my-app: its private key was not found on this instance; select the private key again.')
        ->and($result['warnings'])->toContain('Backup of database app-db: S3 upload was turned off because its S3 storage was not found.');
});

test('export warns about DNS records of another team', function () {
    $bundle = $this->exporter->export($this->server);
    expect(implode(' ', $bundle['warnings']))->not->toContain('DNS record');

    ManagedDnsRecord::factory()->create()->references()->create([
        'resource_type' => $this->application->getMorphClass(),
        'resource_id' => $this->application->id,
    ]);

    $bundle = $this->exporter->export($this->server->fresh());

    expect(implode(' ', $bundle['warnings']))->toContain('because its DNS provider token belongs to another team. The target instance does not manage it.');
});

/**
 * Removes the source copies of the resources of beforeEach, so the target can import them with their uuids.
 */
function removeTransferSourceResources(object $test): void
{
    $test->service->forceDelete();
    $test->application->forceDelete();
    $test->database->forceDelete();
    $test->server->forceDelete();
}

function transferTestGithubApp(Team $team, string $uuid, string $name): GithubApp
{
    $githubApp = new GithubApp;
    $githubApp->forceFill([
        'name' => $name,
        'api_url' => 'https://api.github.com',
        'html_url' => 'https://github.com',
        'organization' => 'acme',
        'app_id' => 4242,
        'installation_id' => 4343,
        'team_id' => $team->id,
        'is_system_wide' => false,
        'private_key_id' => PrivateKey::factory()->create([
            'team_id' => $team->id,
            'name' => "{$name} key",
            'private_key' => PrivateKey::generateNewKeyPair('ed25519')['private_key'],
        ])->id,
    ]);
    $githubApp->uuid = $uuid;
    $githubApp->save();

    return $githubApp;
}

test('canvas links between transferred resources move with their environment and the other links are left out', function () {
    $user = User::factory()->create();
    $otherServer = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => $this->privateKey->id, 'ip' => '10.55.0.11']);
    $otherDestination = StandaloneDocker::where('server_id', $otherServer->id)->firstOrFail();
    $appOnOtherServer = Application::factory()->create([
        'environment_id' => $this->environment->id,
        'destination_id' => $otherDestination->id,
        'destination_type' => $otherDestination->getMorphClass(),
        'name' => 'stays-here',
    ]);
    $link = fn (Model $source, Model $target, ?string $label) => ResourceLink::create([
        'environment_id' => $this->environment->id,
        'source_type' => $source->getMorphClass(),
        'source_id' => $source->id,
        'target_type' => $target->getMorphClass(),
        'target_id' => $target->id,
        'label' => $label,
        'created_by' => $user->id,
    ]);
    $appToDatabase = $link($this->application, $this->database, 'reads');
    $link($this->service, $this->application, null);
    $link($this->application, $appOnOtherServer, 'calls');
    $deleted = Application::factory()->create(['environment_id' => $this->environment->id, 'destination_id' => $otherDestination->id, 'destination_type' => $otherDestination->getMorphClass()]);
    $moved = $deleted->replicate(['uuid'])->fill(['environment_id' => Environment::factory()->create(['project_id' => $this->environment->project_id])->id]);
    $moved->save();
    $link($this->application, $moved, 'to a resource that is in another environment now');
    $link($this->application, $deleted, 'to a resource that was deleted before links were deleted too');
    DB::table('applications')->where('id', $deleted->id)->delete();

    $bundle = $this->exporter->export($this->server);

    expect($bundle['projects'][0]['environments'][0]['resource_links'])->toHaveCount(2)
        ->and($bundle['warnings'])->toContain('1 link between resources on the environment canvas is not transferred, because one of the linked resources stays on this instance.');

    removeTransferSourceResources($this);
    ResourceLink::query()->delete();
    $targetTeam = Team::factory()->create();

    $this->importer->import($bundle, teamId: $targetTeam->id);

    $environment = Project::where('team_id', $targetTeam->id)->sole()->environments()->sole();
    $application = Application::where('uuid', $this->application->uuid)->sole();
    $database = StandalonePostgresql::where('uuid', $this->database->uuid)->sole();
    $service = Service::where('uuid', $this->service->uuid)->sole();
    $links = ResourceLink::where('environment_id', $environment->id)->orderBy('id')->get();

    expect($links)->toHaveCount(2)
        ->and($links[0]->only(['uuid', 'source_type', 'source_id', 'target_type', 'target_id', 'label', 'created_by']))->toBe([
            'uuid' => $appToDatabase->uuid,
            'source_type' => $application->getMorphClass(),
            'source_id' => $application->id,
            'target_type' => $database->getMorphClass(),
            'target_id' => $database->id,
            'label' => 'reads',
            'created_by' => null,
        ])
        ->and($links[1]->only(['source_type', 'source_id', 'target_type', 'target_id', 'label']))->toBe([
            'source_type' => $service->getMorphClass(),
            'source_id' => $service->id,
            'target_type' => $application->getMorphClass(),
            'target_id' => $application->id,
            'label' => null,
        ]);
});

test('the project icon moves with the project into the icon storage of the target', function () {
    Storage::fake('images');
    $icon = "\xFF\xD8\xFF\xE0\x00\x10JFIF\x00transfer-icon";
    Storage::disk('images')->put("project-icons/{$this->project->uuid}/icon.jpg", $icon);
    $this->project->forceFill(['icon_path' => "project-icons/{$this->project->uuid}/icon.jpg", 'icon_storage_type' => 'local'])->saveQuietly();

    $bundle = $this->exporter->export($this->server);

    expect($bundle['projects'][0]['icon'])->toBe(['content_base64' => base64_encode($icon), 'extension' => 'jpg', 'mime' => 'image/jpeg']);

    removeTransferSourceResources($this);
    $targetTeam = Team::factory()->create();

    $this->importer->import($bundle, teamId: $targetTeam->id);

    $project = Project::where('team_id', $targetTeam->id)->sole();
    expect($project->uuid)->not->toBe($this->project->uuid)
        ->and($project->only(['icon_path', 'icon_storage_type', 'icon_s3_storage_id']))->toBe([
            'icon_path' => "project-icons/{$project->uuid}/icon.jpg",
            'icon_storage_type' => 'local',
            'icon_s3_storage_id' => null,
        ])
        ->and(Storage::disk('images')->get($project->icon_path))->toBe($icon);
});

test('a project icon that cannot be read or is too large is not exported and the export warns', function (?string $stored, string $warning) {
    Storage::fake('images');
    if ($stored !== null) {
        Storage::disk('images')->put('project-icons/transfer/icon.jpg', $stored);
    }
    $this->project->forceFill(['icon_path' => 'project-icons/transfer/icon.jpg', 'icon_storage_type' => 'local'])->saveQuietly();

    $bundle = $this->exporter->export($this->server);

    expect($bundle['projects'][0]['icon'])->toBeNull()
        ->and($bundle['warnings'])->toContain($warning);
})->with([
    'missing file' => [null, 'The icon of project Transfer Project cannot be read, so it is not transferred. Upload it again on the target instance.'],
    'larger than 2 MB' => [str_repeat('x', ServerTransferExporter::MAX_PROJECT_ICON_BYTES + 1), 'The icon of project Transfer Project is larger than 2 MB, so it is not transferred. Upload it again on the target instance.'],
]);

test('import stores only a JPEG project icon and warns about other content', function () {
    Storage::fake('images');
    $bundle = $this->exporter->export($this->server);
    $bundle['projects'][0]['icon'] = ['content_base64' => base64_encode('<svg onload="alert(1)"/>'), 'extension' => 'jpg', 'mime' => 'image/jpeg'];
    removeTransferSourceResources($this);
    $targetTeam = Team::factory()->create();

    $result = $this->importer->import($bundle, teamId: $targetTeam->id);

    expect(Project::where('team_id', $targetTeam->id)->sole()->icon_path)->toBeNull()
        ->and(Storage::disk('images')->allFiles())->toBe([])
        ->and($result['warnings'])->toContain('The icon of project Transfer Project was not imported, because it is not a JPEG image. Upload it again in the project settings.');
});

test('only environments with a resource of the server are exported', function () {
    SharedEnvironmentVariable::create(['key' => 'PROJECT_KEY', 'value' => 'project', 'type' => 'project', 'project_id' => $this->project->id, 'team_id' => $this->team->id]);
    SharedEnvironmentVariable::create(['key' => 'PRODUCTION_KEY', 'value' => 'production', 'type' => 'environment', 'environment_id' => $this->environment->id, 'team_id' => $this->team->id]);
    $staging = Environment::factory()->create(['project_id' => $this->project->id, 'name' => 'staging']);
    SharedEnvironmentVariable::create(['key' => 'STAGING_KEY', 'value' => 'staging', 'type' => 'environment', 'environment_id' => $staging->id, 'team_id' => $this->team->id]);
    $otherServer = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => $this->privateKey->id, 'ip' => '10.55.0.11']);
    $otherDestination = StandaloneDocker::where('server_id', $otherServer->id)->firstOrFail();
    Application::factory()->create([
        'environment_id' => $staging->id,
        'destination_id' => $otherDestination->id,
        'destination_type' => $otherDestination->getMorphClass(),
        'name' => 'staging-app',
    ]);

    $bundle = $this->exporter->export($this->server);

    expect(collect($bundle['projects'][0]['environments'])->pluck('name')->all())->toBe([$this->environment->name])
        ->and(collect($bundle['projects'][0]['shared_environment_variables'])->pluck('key')->all())->toBe(['PROJECT_KEY'])
        ->and(collect($bundle['projects'][0]['environments'][0]['shared_environment_variables'])->pluck('key')->all())->toBe(['PRODUCTION_KEY']);

    removeTransferSourceResources($this);
    $targetTeam = Team::factory()->create();

    $this->importer->import($bundle, teamId: $targetTeam->id);

    $project = Project::where('team_id', $targetTeam->id)->sole();
    expect($project->environments()->pluck('name')->all())->toBe([$this->environment->name])
        ->and(Application::where('name', 'staging-app')->count())->toBe(1)
        ->and(SharedEnvironmentVariable::where('key', 'STAGING_KEY')->count())->toBe(1);
});

test('the GitHub runner config moves disabled with its GitHub App and the bundle lists the manual steps', function () {
    $githubApp = transferTestGithubApp($this->team, 'runner-only-app', 'Runner App');
    $gitlabApp = new GitlabApp;
    $gitlabApp->forceFill(['name' => 'Team GitLab', 'api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com', 'team_id' => $this->team->id, 'is_system_wide' => false]);
    $gitlabApp->save();
    $this->application->forceFill(['source_type' => GitlabApp::class, 'source_id' => $gitlabApp->id])->saveQuietly();
    $config = GithubRunnerConfig::create([
        'server_id' => $this->server->id,
        'github_app_id' => $githubApp->id,
        'labels' => ['coolify', 'gpu'],
        'is_enabled' => true,
        'is_dedicated' => true,
        'allow_pull_requests' => true,
        'max_runners' => 4,
        'docker_mode' => 'dind',
        'runner_image' => 'ghcr.io/acme/runner:1',
        'cpu_limit' => '1.5',
        'memory_limit' => '2g',
        'capacity_wait_timeout' => 30,
        'idle_timeout' => 5,
        'job_timeout' => 120,
    ]);

    $bundle = $this->exporter->export($this->server);

    expect(collect($bundle['github_apps'])->pluck('uuid')->all())->toBe(['runner-only-app'])
        ->and(collect($bundle['private_keys'])->pluck('uuid'))->toContain($githubApp->privateKey->uuid)
        ->and($bundle['github_runner_config']['github_app_uuid'])->toBe('runner-only-app')
        ->and($bundle['post_transfer_checklist'])->toBe([
            'On GitHub, open the settings of GitHub App Runner App. Set the Webhook URL to {target_url}/webhooks/source/github/events, the Setup URL to {target_url}/webhooks/source/github/install, and the Callback URL to {target_url}/login/github/app.',
            'In GitLab, open Settings > Webhooks of every project that uses GitLab App Team GitLab, and set the webhook URL to {target_url}/webhooks/source/gitlab/events.',
            'After the GitHub App sends webhooks to {target_url}, open this server there, check the runner requirements, and enable GitHub runners. Enabling them stops runners that another Coolify instance started on this server.',
            'This instance keeps a copy of the SSH key of the server. On {target_url}, open the SSH key of the server in Security > Private Keys and use Rotate key. It moves the server to a new key and removes the old public key from ~/.ssh/authorized_keys on the server.',
        ])
        ->and(implode(' ', $bundle['warnings']))->not->toContain('webhook URL')
        ->and(implode(' ', $bundle['warnings']))->not->toContain('runner');

    removeTransferSourceResources($this);
    $githubApp->delete();
    $gitlabApp->delete();
    $targetTeam = Team::factory()->create();

    $result = $this->importer->import($bundle, teamId: $targetTeam->id);

    $importedApp = GithubApp::where('uuid', 'runner-only-app')->where('team_id', $targetTeam->id)->sole();
    $imported = GithubRunnerConfig::where('server_id', Server::where('uuid', $result['server_uuid'])->sole()->id)->sole();
    expect($imported->uuid)->toBe($config->uuid)
        ->and($imported->github_app_id)->toBe($importedApp->id)
        ->and($imported->is_enabled)->toBeFalse()
        ->and($imported->only(['labels', 'is_dedicated', 'allow_pull_requests', 'max_runners', 'runner_image', 'cpu_limit', 'memory_limit', 'capacity_wait_timeout', 'idle_timeout', 'job_timeout']))->toBe([
            'labels' => ['coolify', 'gpu'],
            'is_dedicated' => true,
            'allow_pull_requests' => true,
            'max_runners' => 4,
            'runner_image' => 'ghcr.io/acme/runner:1',
            'cpu_limit' => '1.5',
            'memory_limit' => '2g',
            'capacity_wait_timeout' => 30,
            'idle_timeout' => 5,
            'job_timeout' => 120,
        ])
        ->and($imported->docker_mode->value)->toBe('dind')
        ->and($result['checklist'])->toContain('On GitHub, open the settings of GitHub App Runner App. Set the Webhook URL to https://coolify-a.test/webhooks/source/github/events, the Setup URL to https://coolify-a.test/webhooks/source/github/install, and the Callback URL to https://coolify-a.test/login/github/app.')
        ->and(implode(' ', $result['warnings']))->not->toContain('webhook URL');
});

test('the GitHub runner config re-links a system-wide GitHub App of the target by uuid', function () {
    $systemWide = transferTestGithubApp($this->team, 'system-runner-app', 'System Runner App');
    $systemWide->forceFill(['is_system_wide' => true])->save();
    GithubRunnerConfig::create(['server_id' => $this->server->id, 'github_app_id' => $systemWide->id, 'labels' => ['coolify']]);

    $bundle = $this->exporter->export($this->server);
    expect($bundle['github_apps'])->toBe([]);
    removeTransferSourceResources($this);

    $result = $this->importer->import($bundle, teamId: Team::factory()->create()->id);

    expect(GithubRunnerConfig::where('server_id', Server::where('uuid', $result['server_uuid'])->sole()->id)->sole()->github_app_id)->toBe($systemWide->id);
});

test('the GitHub runner config is not imported when its GitHub App is missing on the target', function () {
    $githubApp = transferTestGithubApp($this->team, 'missing-runner-app', 'Runner App');
    GithubRunnerConfig::create(['server_id' => $this->server->id, 'github_app_id' => $githubApp->id, 'labels' => ['coolify']]);

    $bundle = $this->exporter->export($this->server);
    $bundle['github_apps'] = [];
    removeTransferSourceResources($this);
    $githubApp->delete();

    $result = $this->importer->import($bundle, teamId: Team::factory()->create()->id);

    expect(GithubRunnerConfig::count())->toBe(0)
        ->and($result['warnings'])->toContain('The GitHub runner settings of this server were not imported, because their GitHub App was not found on this instance. Set up GitHub runners on the server again.');
});

test('the checklist asks to move manual webhooks of git applications without a private App', function () {
    $this->application->forceFill(['source_type' => null, 'source_id' => null])->saveQuietly();

    $checklist = implode("\n", $this->exporter->export($this->server)['post_transfer_checklist']);

    expect($checklist)->toContain('If a repository of these applications has a manual webhook to Coolify, change its URL to the target: my-app.')
        ->toContain('{target_url}/webhooks/source/gitea/events/manual');
});

test('the checklist asks to link the environment again when only a database or service is managed by coolify.json', function () {
    $this->service->forceFill(['config_key' => 'cache'])->saveQuietly();

    $checklist = implode("\n", $this->exporter->export($this->server)['post_transfer_checklist']);

    expect($checklist)->toContain('Some resources were managed by coolify.json.');
});

test('the checklist does not ask about manual webhooks for an application that deploys through a private GitHub App', function () {
    $githubApp = GithubApp::create([
        'name' => 'private-app', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com',
        'team_id' => $this->team->id, 'is_system_wide' => false, 'is_public' => false,
    ]);
    $this->application->forceFill(['source_type' => GithubApp::class, 'source_id' => $githubApp->id])->saveQuietly();

    $checklist = implode("\n", $this->exporter->export($this->server)['post_transfer_checklist']);

    expect($checklist)->not->toContain('manual webhook');
});

test('a claimed import starts the finish list and returns the server URL', function () {
    $bundle = $this->exporter->export($this->server);
    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();

    $result = $this->importer->import($bundle, teamId: $this->team->id);

    $server = Server::where('uuid', $result['server_uuid'])->firstOrFail();
    expect($result['server_url'])->toBe('https://coolify-a.test/server/'.$server->uuid)
        ->and(data_get($server->server_metadata, 'transfer.status'))->toBe('claimed')
        ->and(collect(data_get($server->server_metadata, 'transfer.finish.items'))->pluck('key'))->toContain('server_connection:server');
});

test('an application with a system-wide GitHub App that the target lacks is listed for a git source check', function () {
    $systemApp = GithubApp::create(['name' => 'Coolify GitHub', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'team_id' => 0, 'is_system_wide' => true]);
    $this->application->forceFill(['source_type' => GithubApp::class, 'source_id' => $systemApp->id])->saveQuietly();
    $bundle = $this->exporter->export($this->server);
    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();
    $systemApp->delete();

    $result = $this->importer->import($bundle, teamId: $this->team->id);

    $server = Server::where('uuid', $result['server_uuid'])->firstOrFail();
    expect(data_get($bundle, 'projects.0.environments.0.applications.0.source.system_wide'))->toBeTrue()
        ->and(data_get($server->server_metadata, 'transfer.git_source_applications'))->toBe([$this->application->uuid])
        ->and(collect(data_get($server->server_metadata, 'transfer.finish.items'))->pluck('key'))->toContain("git_source:{$this->application->uuid}");
});

/**
 * Moves the beforeEach server to a new team after the source forgot its scan rules.
 *
 * @param  array<string, mixed>  $bundle
 * @return array{result: array<string, mixed>, team: Team}
 */
function importScanRulesBundle(object $test, array $bundle): array
{
    // The source instance no longer manages the rules of the moved server and applications.
    ImageScanPolicy::query()->whereIn('scope_type', [$test->server->getMorphClass(), $test->application->getMorphClass()])->delete();
    ImageScanIgnore::query()->delete();
    $test->service->forceDelete();
    $test->application->forceDelete();
    $test->database->forceDelete();
    $test->server->forceDelete();

    $team = Team::factory()->create();

    return ['result' => $test->importer->import($bundle, teamId: $team->id), 'team' => $team];
}

test('scan rules and ignores of the server and its applications move, linked by uuid, and the opt-ins move', function () {
    $user = User::factory()->create();
    $this->server->settings->forceFill(['is_image_scan_enabled' => true, 'image_candidate_scans_today' => 7, 'image_candidate_scans_date' => '2031-02-03'])->saveQuietly();
    $this->application->settings->forceFill(['is_image_scan_enabled' => false, 'image_builds_by_team' => true])->saveQuietly();
    ImageScanPolicy::factory()->create(['scope_type' => $this->server->getMorphClass(), 'scope_id' => $this->server->id, 'gate_mode' => 'on', 'count_medium' => false]);
    ImageScanPolicy::factory()->create(['scope_type' => $this->application->getMorphClass(), 'scope_id' => $this->application->id, 'on_scan_error' => 'block', 'count_medium' => true]);
    ImageScanPolicy::factory()->create(['scope_type' => $this->team->getMorphClass(), 'scope_id' => $this->team->id, 'gate_mode' => 'strict']);
    ImageScanIgnore::factory()->create([
        'team_id' => $this->team->id, 'resource_type' => $this->application->getMorphClass(), 'resource_id' => $this->application->id,
        'vulnerability_id' => 'CVE-2024-12345', 'package' => 'openssl', 'reason' => 'Not reachable', 'expires_at' => '2031-06-01 00:00:00', 'created_by' => $user->id,
    ]);
    ImageScanIgnore::factory()->create([
        'team_id' => $this->team->id, 'resource_type' => $this->database->getMorphClass(), 'resource_id' => $this->database->id, 'vulnerability_id' => null, 'package' => 'libpq',
    ]);
    $teamWide = ImageScanIgnore::factory()->create(['team_id' => $this->team->id]);

    $bundle = $this->exporter->export($this->server->fresh());

    expect($bundle['warnings'])->toContain('Team-wide vulnerability ignores stay on this instance.')
        ->and(data_get($bundle, 'server.settings.is_image_scan_enabled'))->toBeTrue()
        ->and(data_get($bundle, 'server.settings'))->not->toHaveKeys(['image_candidate_scans_today', 'image_candidate_scans_date'])
        ->and($bundle['image_scan_policies'])->toHaveCount(2)
        ->and($bundle['image_scan_ignores'])->toHaveCount(2)
        ->and(json_encode($bundle['image_scan_ignores']))->not->toContain($teamWide->vulnerability_id);

    ['result' => $result, 'team' => $team] = importScanRulesBundle($this, $bundle);

    $server = Server::where('uuid', $result['server_uuid'])->firstOrFail();
    $app = Application::query()->where('name', 'my-app')->firstOrFail();
    $database = StandalonePostgresql::query()->where('name', 'app-db')->firstOrFail();

    $serverPolicy = ImageScanPolicy::query()->where('scope_type', $server->getMorphClass())->where('scope_id', $server->id)->firstOrFail();
    $appPolicy = ImageScanPolicy::query()->where('scope_type', $app->getMorphClass())->where('scope_id', $app->id)->firstOrFail();
    $ignore = ImageScanIgnore::query()->where('resource_type', $app->getMorphClass())->where('resource_id', $app->id)->firstOrFail();

    expect($server->settings->is_image_scan_enabled)->toBeTrue()
        ->and($server->settings->image_candidate_scans_today)->toBe(0)
        ->and($server->settings->image_candidate_scans_date)->toBeNull()
        ->and($app->settings->is_image_scan_enabled)->toBeFalse()
        ->and($app->settings->image_builds_by_team)->toBeTrue()
        ->and($serverPolicy->gate_mode->value)->toBe('on')
        ->and($serverPolicy->on_scan_error)->toBeNull()
        ->and($appPolicy->on_scan_error->value)->toBe('block')
        ->and($appPolicy->gate_mode)->toBeNull()
        ->and($serverPolicy->count_medium)->toBeFalse()
        ->and($appPolicy->count_medium)->toBeTrue()
        ->and($ignore->team_id)->toBe($team->id)
        ->and($ignore->created_by)->toBeNull()
        ->and($ignore->vulnerability_id)->toBe('CVE-2024-12345')
        ->and($ignore->package)->toBe('openssl')
        ->and($ignore->reason)->toBe('Not reachable')
        ->and($ignore->expires_at->format('Y-m-d'))->toBe('2031-06-01')
        ->and(ImageScanIgnore::query()->where('resource_type', $database->getMorphClass())->where('resource_id', $database->id)->where('package', 'libpq')->exists())->toBeTrue()
        ->and(ImageScanIgnore::query()->where('team_id', $team->id)->count())->toBe(2)
        ->and(ImageScanPolicy::query()->whereNotNull('scope_type')->count())->toBe(3);
});

test('team scan rules that the server inherits move as rules of the server, so the gate is not weaker on the target', function () {
    ImageScanPolicy::factory()->create(['scope_type' => $this->server->getMorphClass(), 'scope_id' => $this->server->id, 'gate_mode' => 'on', 'on_scan_error' => null]);
    ImageScanPolicy::factory()->create(['scope_type' => $this->team->getMorphClass(), 'scope_id' => $this->team->id, 'gate_mode' => 'strict', 'on_scan_error' => 'block', 'count_medium' => true]);

    $bundle = $this->exporter->export($this->server->fresh());

    expect(collect($bundle['image_scan_policies'])->firstWhere('scope_kind', 'server'))
        ->toMatchArray(['scope_uuid' => $this->server->uuid, 'gate_mode' => 'on', 'on_scan_error' => 'block', 'count_medium' => true]);

    ['result' => $result] = importScanRulesBundle($this, $bundle);

    $server = Server::where('uuid', $result['server_uuid'])->firstOrFail();
    $serverPolicy = ImageScanPolicy::query()->where('scope_type', $server->getMorphClass())->where('scope_id', $server->id)->firstOrFail();
    expect($serverPolicy->gate_mode->value)->toBe('on')
        ->and($serverPolicy->on_scan_error->value)->toBe('block')
        ->and($serverPolicy->count_medium)->toBeTrue();
});

test('team scan rules move as rules of the server also when the server has none of its own', function () {
    ImageScanPolicy::factory()->create(['scope_type' => $this->team->getMorphClass(), 'scope_id' => $this->team->id, 'gate_mode' => 'strict', 'on_scan_error' => null, 'count_medium' => false]);

    $bundle = $this->exporter->export($this->server->fresh());

    expect($bundle['image_scan_policies'])->toBe([
        ['scope_kind' => 'server', 'scope_uuid' => $this->server->uuid, 'gate_mode' => 'strict', 'on_scan_error' => null, 'count_medium' => false],
    ]);

    ['result' => $result] = importScanRulesBundle($this, $bundle);

    $server = Server::where('uuid', $result['server_uuid'])->firstOrFail();
    $serverPolicy = ImageScanPolicy::query()->where('scope_type', $server->getMorphClass())->where('scope_id', $server->id)->firstOrFail();
    expect($serverPolicy->gate_mode->value)->toBe('strict')
        ->and($serverPolicy->on_scan_error)->toBeNull()
        ->and($serverPolicy->count_medium)->toBeFalse();
});

test('scan rules of a bundle from an older version map Block deploys on to strict and drop the alert level', function () {
    $bundle = $this->exporter->export($this->server->fresh());
    $appUuid = $this->application->uuid;
    $bundle['image_scan_policies'] = [
        ['scope_kind' => 'server', 'scope_uuid' => $this->server->uuid, 'alert_level' => 'high', 'gate_enabled' => true, 'on_scan_error' => 'block'],
        ['scope_kind' => 'application', 'scope_uuid' => $appUuid, 'alert_level' => 'medium', 'gate_enabled' => false, 'on_scan_error' => null],
    ];

    ['result' => $result] = importScanRulesBundle($this, $bundle);

    $server = Server::where('uuid', $result['server_uuid'])->firstOrFail();
    $app = Application::query()->where('name', 'my-app')->firstOrFail();
    $serverPolicy = ImageScanPolicy::query()->where('scope_type', $server->getMorphClass())->where('scope_id', $server->id)->firstOrFail();
    $appPolicy = ImageScanPolicy::query()->where('scope_type', $app->getMorphClass())->where('scope_id', $app->id)->firstOrFail();

    expect($serverPolicy->gate_mode->value)->toBe('strict')
        ->and($serverPolicy->on_scan_error->value)->toBe('block')
        ->and($appPolicy->gate_mode->value)->toBe('off')
        ->and($serverPolicy->count_medium)->toBeNull()
        ->and($appPolicy->getAttributes())->not->toHaveKeys(['alert_level', 'gate_enabled'])
        ->and(collect($result['warnings'])->filter(fn (string $warning) => str_contains($warning, 'scan rules')))->toHaveCount(0);
});

test('scan rules of an older bundle with a Block deploys value that is not a boolean are dropped with a warning', function () {
    $bundle = $this->exporter->export($this->server->fresh());
    $bundle['image_scan_policies'] = [
        ['scope_kind' => 'server', 'scope_uuid' => $this->server->uuid, 'alert_level' => 'high', 'gate_enabled' => 'yes', 'on_scan_error' => 'block'],
    ];

    ['result' => $result] = importScanRulesBundle($this, $bundle);

    expect(ImageScanPolicy::query()->whereNotNull('scope_type')->count())->toBe(0)
        ->and(collect($result['warnings'])->filter(fn (string $warning) => str_contains($warning, 'scan rules of the server were not imported')))->toHaveCount(1);
});

test('no team-wide ignore warning is exported when the team has none', function () {
    ImageScanIgnore::factory()->create(['team_id' => $this->team->id, 'resource_type' => $this->application->getMorphClass(), 'resource_id' => $this->application->id]);

    $bundle = $this->exporter->export($this->server->fresh());

    expect($bundle['warnings'])->not->toContain('Team-wide vulnerability ignores stay on this instance.');
});

test('scan rules that fail the validation of the UI or point to nothing in the bundle are dropped with a warning', function () {
    $bundle = $this->exporter->export($this->server->fresh());
    $appUuid = $this->application->uuid;
    $ignore = fn (array $fields): array => ['resource_kind' => 'application', 'resource_uuid' => $appUuid, 'vulnerability_id' => 'CVE-2024-1', 'package' => null, 'reason' => 'ok', 'expires_at' => null, ...$fields];
    $bundle['image_scan_policies'] = [
        ['scope_kind' => 'server', 'scope_uuid' => $this->server->uuid, 'gate_mode' => 'always', 'on_scan_error' => null],
        ['scope_kind' => 'application', 'scope_uuid' => $appUuid, 'gate_mode' => 'strict', 'on_scan_error' => 'deploy'],
        ['scope_kind' => 'application', 'scope_uuid' => 'missing-app', 'gate_mode' => 'on', 'on_scan_error' => null],
    ];
    $bundle['image_scan_ignores'] = [
        $ignore(['vulnerability_id' => 'bad id; rm -rf /']),
        $ignore(['vulnerability_id' => null, 'package' => null]),
        $ignore(['reason' => str_repeat('a', 501)]),
        $ignore(['reason' => '']),
        $ignore(['resource_uuid' => 'missing-app']),
        $ignore(['vulnerability_id' => 'GHSA-abcd-1234']),
    ];

    ['result' => $result, 'team' => $team] = importScanRulesBundle($this, $bundle);

    expect(ImageScanIgnore::query()->where('team_id', $team->id)->pluck('vulnerability_id')->all())->toBe(['GHSA-abcd-1234'])
        ->and(ImageScanPolicy::query()->whereNotNull('scope_type')->pluck('gate_mode')->map(fn ($mode) => $mode?->value)->all())->toBe(['strict'])
        ->and(collect($result['warnings'])->filter(fn (string $warning) => str_contains($warning, 'vulnerability ignore')))->toHaveCount(5)
        ->and(collect($result['warnings'])->filter(fn (string $warning) => str_contains($warning, 'scan rules')))->toHaveCount(2);
});

test('an ignore that the import created before is not created again', function () {
    $bundle = $this->exporter->export($this->server->fresh());
    $entry = ['resource_kind' => 'application', 'resource_uuid' => $this->application->uuid, 'vulnerability_id' => 'CVE-2024-7', 'package' => null, 'reason' => 'Not reachable', 'expires_at' => null];
    $bundle['image_scan_ignores'] = [$entry, $entry, [...$entry, 'vulnerability_id' => null, 'package' => 'openssl'], [...$entry, 'vulnerability_id' => null, 'package' => 'openssl']];

    ['result' => $result, 'team' => $team] = importScanRulesBundle($this, $bundle);

    expect(ImageScanIgnore::query()->where('team_id', $team->id)->count())->toBe(2)
        ->and($result['created']['image_scan_ignores'])->toBe(2);
});

test('import keeps distinct storage UUIDs separate at the same endpoint', function () {
    $method = new ReflectionMethod(ServerTransferImporter::class, 'importS3Storage');
    $payload = [
        'uuid' => 'storage-one',
        'region' => 'us-east-1',
        'bucket' => '/backups',
        'type' => 'sftp',
        'endpoint' => 'sftp://backup.example.test',
        'key' => 'first-user',
        'secret' => 'first-password',
    ];

    $first = $method->invoke($this->importer, $payload, $this->team->id, true);
    $second = $method->invoke($this->importer, array_replace($payload, [
        'uuid' => 'storage-two',
        'key' => 'second-user',
        'secret' => 'second-password',
    ]), $this->team->id, true);
    $repeated = $method->invoke($this->importer, $payload, $this->team->id, true);

    expect($second->id)->not->toBe($first->id);
    expect($second->key)->toBe('second-user');
    expect($second->secret)->toBe('second-password');
    expect($repeated->id)->toBe($first->id);
});

it('rejects backup storage with an unresolved private key', function () {
    $method = new ReflectionMethod(ServerTransferImporter::class, 'importS3Storage');
    $importer = new ServerTransferImporter;

    expect(fn () => $method->invoke($importer, [
        'private_key_uuid' => 'missing-key',
        'key' => 'user',
        'secret' => 'password',
        'region' => 'us-east-1',
        'endpoint' => 'sftp://backup.test',
        'bucket' => '/backups',
    ], $this->team->id, false))->toThrow(RuntimeException::class, 'Backup storage private key is missing.');
    expect(S3Storage::where('endpoint', 'sftp://backup.test')->exists())->toBeFalse();
});

it('imports password authenticated backup storage without a private key', function () {
    $method = new ReflectionMethod(ServerTransferImporter::class, 'importS3Storage');
    $storage = $method->invoke(new ServerTransferImporter, [
        'type' => 'sftp',
        'region' => 'us-east-1',
        'endpoint' => 'sftp://backup.test',
        'bucket' => '/backups',
        'key' => 'backup-user',
        'secret' => 'backup-password',
    ], $this->team->id, false);

    expect($storage->private_key_id)->toBeNull()
        ->and((bool) $storage->is_usable)->toBeFalse()
        ->and($storage->secret)->toBe('backup-password');
});

it('imports a backup storage as unusable until this instance tests its connection', function () {
    $method = new ReflectionMethod(ServerTransferImporter::class, 'importS3Storage');
    $storage = $method->invoke(new ServerTransferImporter, [
        'region' => 'us-east-1',
        'endpoint' => 'https://93.184.216.34',
        'bucket' => 'backups',
        'key' => 'key',
        'secret' => 'secret',
        'is_usable' => true,
    ], $this->team->id, false);

    expect((bool) $storage->is_usable)->toBeFalse();
});

it('rejects a bundle with a backup storage on a loopback endpoint', function () {
    $bundle = $this->exporter->export($this->server);
    removeTransferSourceResources($this);
    $bundle['s3_storages'] = [[
        'uuid' => 'loopback-storage',
        'region' => 'us-east-1',
        'endpoint' => 'http://127.0.0.1:9000',
        'bucket' => 'backups',
        'key' => 'key',
        'secret' => 'secret',
    ]];

    expect(fn () => $this->importer->import($bundle, teamId: Team::factory()->create()->id))
        ->toThrow(ValidationException::class);
    expect(S3Storage::where('endpoint', 'http://127.0.0.1:9000')->exists())->toBeFalse();
});

it('moves the saved SFTP host key with the backup storage', function () {
    $hostKey = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAILhw/KsYTF9TQOwQX1EAM3gI5oxDS9Daz5nNuCixSRXT';
    $storage = S3Storage::create([
        'type' => 'sftp',
        'name' => 'SFTP backups',
        'region' => 'us-east-1',
        'key' => 'backup',
        'secret' => 'password',
        'endpoint' => 'sftp://93.184.216.34:2222/backups',
        'team_id' => $this->team->id,
    ]);
    $storage->forceFill(['sftp_host_key' => $hostKey])->save();
    $this->backup->update(['s3_storage_id' => $storage->id, 'save_s3' => true]);

    $bundle = $this->exporter->export($this->server);
    removeTransferSourceResources($this);
    $storage->forceDelete();

    $this->importer->import($bundle, teamId: Team::factory()->create()->id);

    expect(S3Storage::where('endpoint', 'sftp://93.184.216.34:2222/backups')->sole()->sftp_host_key)->toBe($hostKey);
});

/**
 * Exports the server with a database backup to a storage, then imports it with new UUIDs into a team that already
 * has `$existing`. Returns the storage of the imported backup and the number of storages of the target team.
 *
 * @param  array<string, mixed>  $source
 * @param  array<string, mixed>  $existing
 * @return array{0: S3Storage, 1: S3Storage, 2: int}
 */
function transferBackupStorageIntoTeamWith(object $test, array $source, array $existing): array
{
    $defaults = ['name' => 'Backups', 'region' => 'us-east-1', 'secret' => 'secret', 'team_id' => $test->team->id];
    $storage = S3Storage::create([...$defaults, ...$source]);
    $test->backup->update(['s3_storage_id' => $storage->id, 'save_s3' => true]);
    $bundle = $test->exporter->export($test->server);
    removeTransferSourceResources($test);
    $storage->forceDelete();

    $target = Team::factory()->create();
    $existingStorage = S3Storage::create([...$defaults, ...$existing, 'name' => 'Existing', 'team_id' => $target->id]);
    $result = $test->importer->import($bundle, teamId: $target->id, preserveUuids: false, adoptMode: false);
    $importedStorage = Server::where('uuid', $result['server_uuid'])->firstOrFail()
        ->databases()->sole()->scheduledBackups()->sole()->s3;

    return [$importedStorage, $existingStorage, S3Storage::where('team_id', $target->id)->count()];
}

test('a transfer with new UUIDs reuses the S3 storage of the target team with the same endpoint, bucket and key', function () {
    $s3 = ['endpoint' => 'https://93.184.216.34', 'bucket' => 'backups', 'key' => 'AKIASAME'];

    [$imported, $existing, $count] = transferBackupStorageIntoTeamWith($this, $s3, $s3);

    expect($imported->id)->toBe($existing->id)->and($count)->toBe(1);
});

test('a transfer does not reuse an S3 storage with another key', function () {
    [$imported, $existing, $count] = transferBackupStorageIntoTeamWith($this,
        ['endpoint' => 'https://93.184.216.34', 'bucket' => 'backups', 'key' => 'AKIASOURCE'],
        ['endpoint' => 'https://93.184.216.34', 'bucket' => 'backups', 'key' => 'AKIATARGET'],
    );

    expect($imported->id)->not->toBe($existing->id)
        ->and($imported->key)->toBe('AKIASOURCE')
        ->and($count)->toBe(2);
});

test('a transfer does not merge SFTP storages on the same host', function (string $existingKey) {
    [$imported, $existing, $count] = transferBackupStorageIntoTeamWith($this,
        ['type' => 'sftp', 'endpoint' => 'sftp://93.184.216.34/backups', 'key' => 'source-user'],
        ['type' => 'sftp', 'endpoint' => 'sftp://93.184.216.34/backups', 'key' => $existingKey],
    );

    expect($imported->id)->not->toBe($existing->id)
        ->and($imported->key)->toBe('source-user')
        ->and($count)->toBe(2);
})->with(['another login' => ['target-user'], 'the same login' => ['source-user']]);

test('import clears trust metadata when the host key normalizes to null', function (?string $hostKey) {
    $method = new ReflectionMethod(ServerTransferImporter::class, 'importServer');
    $server = $method->invoke($this->importer, [
        'name' => 'imported-server',
        'ip' => '10.55.0.99',
        'settings' => [
            'ssh_host_key' => $hostKey,
            'ssh_host_key_trusted_at' => '2026-01-01 12:00:00',
        ],
    ], $this->privateKey, $this->team->id, false, false);

    expect($server->settings->fresh())
        ->ssh_host_key->toBeNull()
        ->ssh_host_key_source->toBeNull()
        ->ssh_host_key_trusted_at->toBeNull();
})->with([null, '', '# comment only', 'invalid key']);

test('the pinned host key moves with the server', function () {
    $hostKey = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKgKlP9E2JBLjQ8DDxZUaI5vOJlvo8Uv06UAyqDbyC2I';
    $this->server->settings->forceFill([
        'ssh_host_key' => $hostKey,
        'ssh_host_key_source' => 'tofu',
        'ssh_host_key_trusted_at' => '2026-01-01 12:00:00',
        'ssh_host_key_pending' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHjaL3Lqt0tZl4iVZw8x1v2b9fM8r6Yq0nH0bUq3dQ0h',
        'is_ssh_host_key_check_disabled' => true,
        'is_ssh_host_key_check_enforced' => true,
    ])->save();
    $bundle = json_decode(json_encode($this->exporter->export($this->server->fresh())), true);
    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();

    $result = $this->importer->import($bundle, teamId: $this->team->id);

    $settings = Server::where('uuid', $result['server_uuid'])->firstOrFail()->settings;
    expect($settings)
        ->ssh_host_key->toBe($hostKey)
        ->ssh_host_key_source->toBe('transfer')
        ->ssh_host_key_pending->toBeNull()
        ->is_ssh_host_key_check_disabled->toBeTrue()
        ->is_ssh_host_key_check_enforced->toBeTrue()
        ->and($settings->ssh_host_key_trusted_at->toDateTimeString())->toBe('2026-01-01 12:00:00');
});

test('the image scanner limits move with the server', function () {
    $this->server->settings->forceFill([
        'image_scan_syft_timeout' => 1800,
        'image_scan_grype_timeout' => 1200,
        'image_scan_cpus' => 2.0,
        'image_scan_memory_mb' => 4096,
        'image_rescan_days' => 14,
    ])->saveQuietly();

    $bundle = $this->exporter->export($this->server);
    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();

    $result = $this->importer->import($bundle, teamId: $this->team->id);

    $settings = Server::where('uuid', $result['server_uuid'])->first()->settings;
    expect($settings->image_scan_syft_timeout)->toBe(1800)
        ->and($settings->image_scan_grype_timeout)->toBe(1200)
        ->and($settings->image_scan_cpus)->toBe(2.0)
        ->and($settings->image_scan_memory_mb)->toBe(4096)
        ->and($settings->image_rescan_days)->toBe(14);
});

test('transfer keeps the fork pull request approval state of previews and the approval setting', function () {
    $this->application->settings->forceFill(['is_pr_deployments_public_approval_required' => false])->save();

    $preview = new ApplicationPreview;
    $preview->forceFill([
        'application_id' => $this->application->id,
        'pull_request_id' => 9,
        'pull_request_html_url' => 'https://github.com/example/app/pull/9',
        'fqdn' => 'https://pr-9.app.example.com',
        'is_fork_pull_request' => true,
        'pending_approval_commit' => 'b2c3d4e5f6',
        'approved_commit' => 'a1b2c3d4e5',
        'approved_at' => '2031-02-03 04:05:06',
    ]);
    $preview->uuid = 'preview-pr-9';
    $preview->saveQuietly();

    $bundle = $this->exporter->export($this->server);

    ApplicationPreview::withoutEvents(fn () => ApplicationPreview::withTrashed()->get()->each->forceDelete());
    DB::table('scheduled_volume_backups')->delete();
    DB::table('scheduled_database_backups')->delete();
    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();

    $this->importer->import($bundle, teamId: $this->team->id, preserveUuids: false, adoptMode: false);

    $application = Application::where('name', 'my-app')->sole();
    $importedPreview = $application->previews()->sole();
    expect($application->settings->is_pr_deployments_public_approval_required)->toBeFalse()
        ->and($importedPreview->is_fork_pull_request)->toBeTrue()
        ->and($importedPreview->pending_approval_commit)->toBe('b2c3d4e5f6')
        ->and($importedPreview->approved_commit)->toBe('a1b2c3d4e5')
        ->and($importedPreview->approved_at->toDateTimeString())->toBe('2031-02-03 04:05:06');
});

test('an imported server keeps the status for unknown hosts, and a bundle without it gets the legacy status', function (?array $proxy, int $expected) {
    $bundle = $this->exporter->export($this->server);
    $bundle['server']['proxy'] = $proxy;
    $this->service->forceDelete();
    $this->application->forceDelete();
    $this->database->forceDelete();
    $this->server->forceDelete();

    $result = $this->importer->import($bundle, teamId: $this->team->id);

    expect(Server::where('uuid', $result['server_uuid'])->first()->proxy->get('unknown_host_status'))->toBe($expected);
})->with([
    'no proxy' => [null, Server::LEGACY_UNKNOWN_HOST_STATUS],
    'empty proxy' => [[], Server::LEGACY_UNKNOWN_HOST_STATUS],
    'proxy without the status' => [['type' => 'TRAEFIK'], Server::LEGACY_UNKNOWN_HOST_STATUS],
    'explicit 404' => [['type' => 'TRAEFIK', 'unknown_host_status' => 404], 404],
    'explicit 503' => [['type' => 'TRAEFIK', 'unknown_host_status' => 503], 503],
]);
