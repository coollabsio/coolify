<?php

use App\Actions\Database\StopDatabase;
use App\Livewire\Help;
use App\Livewire\Project\Database\Heading as DatabaseHeading;
use App\Livewire\Server\Sentinel as ServerSentinel;
use App\Livewire\Upgrade;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentConfigRevision;
use App\Models\EnvironmentVariable;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\LocalPersistentVolume;
use App\Models\Node;
use App\Models\NodeBuild;
use App\Models\NodeCluster;
use App\Models\NodeFirewallRule;
use App\Models\NodeOperation;
use App\Models\NodePublishedPort;
use App\Models\NodeStack;
use App\Models\NodeStackDeployment;
use App\Models\NodeVolume;
use App\Models\NodeVolumeMount;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadRevision;
use App\Models\NodeWorkloadSetEntry;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledTask;
use App\Models\ScheduledTaskExecution;
use App\Models\ScheduledVolumeBackup;
use App\Models\SecretManagerLink;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Queue\CallQueuedClosure;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Mail;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Queue;
use Illuminate\Testing\TestResponse;
use Livewire\Livewire;
use Lorisleiva\Actions\Decorators\JobDecorator;
use Symfony\Component\HttpKernel\Exception\HttpException;
use Symfony\Component\Yaml\Yaml;

/*
 * The records and the actors of tests/Fixtures/authz/matrix.yaml.
 */

/**
 * @return array{fixture: array<string, mixed>, actors: array<string, array<string, mixed>>, operations: list<array<string, mixed>>}
 */
function authzMatrix(): array
{
    static $matrix = null;

    return $matrix ??= Yaml::parseFile(__DIR__.'/../Fixtures/authz/matrix.yaml');
}

/**
 * Builds the fixture records. Returns the records by name, and the teams under `team:<name>`.
 *
 * @param  array{teams: array<string, array<string, mixed>>, records: array<string, array<string, mixed>>}  $fixture
 * @return array<string, mixed>
 */
function authzMatrixBuildFixture(array $fixture): array
{
    InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(['id' => 0], ['is_nodes_enabled' => true]));
    $world = [];
    foreach ($fixture['teams'] as $name => $team) {
        $world["team:{$name}"] = Team::factory()->create(['name' => $team['name'], 'show_boarding' => false]);
    }

    foreach ($fixture['records'] as $name => $record) {
        $world[$name] = authzMatrixBuildRecord($name, $record, $world);
    }

    return $world;
}

/**
 * @param  array<string, mixed>  $record
 * @param  array<string, mixed>  $world
 */
function authzMatrixBuildRecord(string $name, array $record, array $world): mixed
{
    $destinationOf = fn (string $server): StandaloneDocker => $world[$server]->standaloneDockers()->firstOrFail();

    switch ($record['type']) {
        case 'server':
            $teamId = $world["team:{$record['team']}"]->id;
            $server = Server::factory()->create([
                'team_id' => $teamId,
                'uuid' => $record['uuid'],
                'name' => $name,
                'private_key_id' => (PrivateKey::query()->where('team_id', $teamId)->first() ?? PrivateKey::factory()->create(['team_id' => $teamId]))->id,
            ]);
            $server->settings->forceFill(['is_reachable' => true, 'is_usable' => true])->saveQuietly();

            return $server;
        case 'destination':
            $destination = $destinationOf($record['server']);
            $destination->forceFill(['uuid' => $record['uuid']])->save();

            return $destination;
        case 'project':
            return Project::factory()->create(['team_id' => $world["team:{$record['team']}"]->id, 'uuid' => $record['uuid'], 'name' => $name]);
        case 'environment':
            $environment = Environment::query()->firstOrNew(['project_id' => $world[$record['project']]->id, 'name' => $name]);
            $environment->uuid = $record['uuid'];
            $environment->save();

            return $environment;

        case 'node_cluster':
            return NodeCluster::factory()->create([
                'team_id' => $world["team:{$record['team']}"]->id,
                'uuid' => $record['uuid'],
                'name' => $name,
                'network_status' => 'active',
            ]);
        case 'node':
            $node = Node::factory()->create([
                'team_id' => $world["team:{$record['team']}"]->id,
                'node_cluster_id' => $world[$record['cluster']]->id,
                'uuid' => $record['uuid'],
                'name' => $name,
                'is_reachable' => true,
                'is_usable' => true,
                'is_ingress' => true,
                'is_builder' => true,
                'workload_cidr' => '198.18.'.Node::query()->count().'.0/24',
                'network_status' => 'active',
                'network_applied_revision' => 1,
                'settings' => ['is_metrics_enabled' => true],
                'metadata' => [
                    'received_at' => now()->toIso8601String(),
                    'cpu_usage_percent' => 10,
                    'cpus' => 2,
                    'memory_bytes' => 1073741824,
                    'memory_used_bytes' => 107374182,
                    'disk_total_bytes' => 10737418240,
                    'disk_available_bytes' => 5368709120,
                    'arch' => 'amd64',
                ],
            ]);

            return $node;
        case 'cluster_application':
        case 'cluster_database':
        case 'cluster_stack_service':
            $environment = $world[$record['environment']];
            $attributes = [
                'team_id' => $world["team:{$record['team']}"]->id,
                'project_id' => $environment->project_id,
                'environment_id' => $environment->id,
                'uuid' => $record['uuid'],
                'name' => $name,
                'source_type' => $record['source_type'] ?? ($record['type'] === 'cluster_application' ? 'dockerfile' : 'image'),
            ];
            if ($record['type'] === 'cluster_database') {
                $attributes['database_type'] = 'postgresql';
            }
            if ($record['type'] === 'cluster_application') {
                $attributes['git_repository'] = 'https://github.com/coollabsio/coolify-examples';
                $attributes['git_branch'] = 'main';
                $attributes['internal_dns_name'] = 'matrix-app';
            }
            if ($record['type'] === 'cluster_stack_service') {
                $attributes['node_stack_id'] = $world[$record['stack']]->id;
                $attributes['stack_service'] = $record['service'] ?? 'web';
            }
            $workload = NodeWorkload::factory()->create($attributes);
            if (isset($record['node'])) {
                $workload->nodes()->attach($world[$record['node']]->id, ['container_ip' => $record['container_ip'] ?? '198.18.0.10', 'instance' => 1]);
            }

            return $workload;
        case 'cluster_preview':
            $parent = $world[$record['application']];
            $preview = NodeWorkload::factory()->previewOf($parent, 1)->create([
                'uuid' => $record['uuid'],
                'name' => $name,
                'source_type' => 'dockerfile',
            ]);
            if (isset($record['node'])) {
                $preview->nodes()->attach($world[$record['node']]->id, ['container_ip' => $record['container_ip'] ?? '198.18.0.20', 'instance' => 1]);
            }

            return $preview;
        case 'cluster_stack':
            return NodeStack::factory()->create([
                'team_id' => $world["team:{$record['team']}"]->id,
                'project_id' => $world[$record['environment']]->project_id,
                'environment_id' => $world[$record['environment']]->id,
                'node_cluster_id' => $world[$record['cluster']]->id,
                'uuid' => $record['uuid'],
                'name' => $name,
                'dns_label' => 'matrix-stack',
                'git_repository' => 'https://github.com/coollabsio/coolify-examples',
                'git_branch' => 'main',
                'variables' => [],
            ]);
        case 'cluster_app_revision':
            $revision = NodeWorkloadRevision::factory()->create([
                'uuid' => $record['uuid'],
                'node_workload_id' => $world[$record['workload']]->id,
                'configuration' => ['restart_policy' => 'unless-stopped'],
                'image' => 'nginx:alpine',
            ]);
            // The workload runs on its servers, so that an action has something to stop or restart.
            foreach ($world[$record['workload']]->nodes as $node) {
                NodeWorkloadSetEntry::create([
                    'node_id' => $node->id,
                    'node_workload_id' => $revision->node_workload_id,
                    'node_workload_revision_id' => $revision->id,
                    'instance' => 1,
                    'desired_state' => 'running',
                    'container_slot' => 'main',
                    'pull_policy' => 'missing',
                ]);
            }

            return $revision;
        case 'cluster_stack_deployment':
            return NodeStackDeployment::create([
                'uuid' => $record['uuid'],
                'node_stack_id' => $world[$record['stack']]->id,
                'status' => NodeStackDeployment::DEPLOYED,
            ]);
        case 'cluster_build':
            return NodeBuild::query()->forceCreate([
                'uuid' => $record['uuid'],
                'node_workload_id' => $world[$record['workload']]->id,
                'node_id' => $world[$record['node']]->id,
                'node_cluster_id' => $world[$record['cluster']]->id,
                'source_type' => 'dockerfile',
                'git_repository' => 'https://github.com/coollabsio/coolify-examples',
                'git_branch' => 'main',
                'status' => 'succeeded',
            ]);
        case 'node_volume':
            $attributes = [
                'uuid' => $record['uuid'],
                'team_id' => $world["team:{$record['team']}"]->id,
                'node_id' => isset($record['node']) ? $world[$record['node']]->id : null,
                'name' => $name,
                'mount_path' => $record['mount_path'] ?? '/data',
            ];
            if (isset($record['workload'])) {
                $attributes['node_workload_id'] = $world[$record['workload']]->id;
            }
            if (isset($record['stack'])) {
                $attributes['node_stack_id'] = $world[$record['stack']]->id;
                $attributes['mount_path'] = $record['mount_path'] ?? null;
            }

            $volume = NodeVolume::create($attributes);
            if (isset($record['mount'])) {
                NodeVolumeMount::create([
                    'node_volume_id' => $volume->id,
                    'node_workload_id' => $world[$record['mount']]->id,
                    'mount_path' => $record['mount_path'] ?? '/data',
                    'read_only' => false,
                ]);
            }

            return $volume;
        case 'cluster_volume_backup':
            return ScheduledVolumeBackup::create([
                'uuid' => $record['uuid'],
                'backupable_type' => $world[$record['volume']]->getMorphClass(),
                'backupable_id' => $world[$record['volume']]->id,
                'team_id' => $world["team:{$record['team']}"]->id,
                'frequency' => 'daily',
                'enabled' => true,
                'save_s3' => false,
                'timeout' => 3600,
            ]);
        case 'cluster_database_backup':
            $workload = $world[$record['workload']];

            return ScheduledDatabaseBackup::forceCreate([
                'uuid' => $record['uuid'],
                'team_id' => $world["team:{$record['team']}"]->id,
                'frequency' => 'daily',
                'enabled' => true,
                'save_s3' => false,
                'database_type' => $workload->getMorphClass(),
                'database_id' => $workload->id,
            ]);
        case 'cluster_task':
            return ScheduledTask::create([
                'uuid' => $record['uuid'],
                'team_id' => $world["team:{$record['team']}"]->id,
                'name' => $name,
                'command' => 'echo matrix',
                'frequency' => '0 0 * * *',
                'timeout' => 300,
                'enabled' => true,
                'node_workload_id' => $world[$record['workload']]->id,
            ]);
        case 'cluster_task_execution':
            return ScheduledTaskExecution::create([
                'scheduled_task_id' => $world[$record['task']]->id,
                'status' => 'success',
                'message' => 'matrix',
            ]);
        case 'cluster_firewall_rule':
            return NodeFirewallRule::factory()->create([
                'uuid' => $record['uuid'],
                'node_cluster_id' => $world[$record['cluster']]->id,
                'source_workload_id' => $world[$record['source']]->id,
                'destination_workload_id' => $world[$record['destination']]->id,
            ]);
        case 'cluster_published_port':
            return NodePublishedPort::factory()->create([
                'uuid' => $record['uuid'],
                'node_cluster_id' => $world[$record['cluster']]->id,
                'node_workload_id' => $world[$record['workload']]->id,
                'protocol' => 'tcp',
                'host_port' => 18080,
                'container_port' => 80,
            ]);
        case 'cluster_operation':
            return NodeOperation::factory()->create([
                'uuid' => $record['uuid'],
                'node_id' => $world[$record['node']]->id,
                'node_workload_id' => isset($record['workload']) ? $world[$record['workload']]->id : null,
                'status' => 'uncertain',
            ]);
        case 'environment_variable':
            $workload = $world[$record['workload']];

            return EnvironmentVariable::create([
                'uuid' => $record['uuid'],
                'key' => $record['variable_key'] ?? 'MATRIX_VAR',
                'value' => 'matrix',
                'resourceable_type' => $workload->getMorphClass(),
                'resourceable_id' => $workload->id,
                'is_preview' => false,
            ]);
        case 'cluster_import':
            Cache::put('node-database-import:'.$world[$record['workload']]->id, [
                'import_id' => $record['uuid'],
                'state' => 'succeeded',
                'source' => 's3',
                'bytes_done' => 1,
                'bytes_total' => 1,
                'updated_at' => now()->toIso8601String(),
            ], now()->addHour());

            return $record['uuid'];
        case 'application':
            $destination = $destinationOf($record['server']);
            $application = Application::factory()->create([
                'uuid' => $record['uuid'],
                'name' => $name,
                'environment_id' => $world[$record['environment']]->id,
                'destination_id' => $destination->id,
                'destination_type' => $destination->getMorphClass(),
                'status' => $record['status'],
            ]);
            foreach ($record['additional_destinations'] ?? [] as $additional) {
                // Go deploys an application on several servers only with an image name.
                $application->forceFill(['docker_registry_image_name' => 'registry.example.com/shop'])->saveQuietly();
                $application->additional_servers()->attach($world[$additional]->server_id, ['standalone_docker_id' => $world[$additional]->id]);
            }
            if (isset($record['successful_deployment_commit'])) {
                ApplicationDeploymentQueue::create([
                    'application_id' => $application->id,
                    'deployment_uuid' => 'mxdeployment0000000000001',
                    'status' => 'finished',
                    'server_id' => $destination->server_id,
                    'destination_id' => $destination->id,
                    'commit' => $record['successful_deployment_commit'],
                    'pull_request_id' => 0,
                ]);
            }

            return $application;
        case 'postgresql':
            $destination = $destinationOf($record['server']);

            return StandalonePostgresql::create([
                'uuid' => $record['uuid'],
                'name' => $name,
                'postgres_user' => 'postgres',
                'postgres_password' => 'password',
                'postgres_db' => 'matrix',
                'image' => 'postgres:17',
                'status' => $record['status'],
                'environment_id' => $world[$record['environment']]->id,
                'destination_id' => $destination->id,
                'destination_type' => $destination->getMorphClass(),
            ]);
        case 'service':
            $destination = $destinationOf($record['server']);

            return Service::factory()->create([
                'uuid' => $record['uuid'],
                'name' => $name,
                'environment_id' => $world[$record['environment']]->id,
                'server_id' => $destination->server_id,
                'destination_id' => $destination->id,
                'destination_type' => $destination->getMorphClass(),
                'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n  postgres:\n    image: postgres:17-alpine\n",
            ]);
        case 'service_application':
            return ServiceApplication::create([
                'uuid' => $record['uuid'],
                'name' => 'web',
                'service_id' => $world[$record['service']]->id,
                'image' => 'nginx:alpine',
                'status' => $record['status'],
                'fqdn' => $record['fqdn'] ?? null,
            ]);
        case 'service_database':
            return ServiceDatabase::create([
                'uuid' => $record['uuid'],
                'name' => 'postgres',
                'service_id' => $world[$record['service']]->id,
                'image' => 'postgres:17-alpine',
                'status' => $record['status'],
            ]);
        case 'volume':
            $owner = $world[$record['resource']];
            $volume = LocalPersistentVolume::create([
                'uuid' => $record['uuid'],
                'name' => $name,
                'mount_path' => '/data',
                'resource_type' => $owner->getMorphClass(),
                'resource_id' => $owner->id,
            ]);
            if ($record['backup_schedule'] ?? false) {
                ScheduledVolumeBackup::create([
                    'uuid' => "{$record['uuid']}b",
                    'backupable_type' => $volume->getMorphClass(),
                    'backupable_id' => $volume->id,
                    'team_id' => $owner->team()->id,
                    'frequency' => 'daily',
                    'enabled' => true,
                    'save_s3' => false,
                    'timeout' => 3600,
                ]);
            }

            return $volume;
        case 'secret_manager_link':
            $resource = $world[$record['resource']];
            $token = IntegrationToken::factory()->for($resource->team())->create(['provider' => 'doppler', 'token' => 'matrix-secret']);

            return SecretManagerLink::create([
                'resourceable_type' => $resource->getMorphClass(),
                'resourceable_id' => $resource->id,
                'integration_token_id' => $token->id,
                'settings' => ['project' => 'matrix', 'config' => 'prd'],
            ]);
        case 'shared_variable':
            $scope = isset($record['environment'])
                ? ['type' => 'environment', 'environment_id' => $world[$record['environment']]->id, 'project_id' => $world[$record['environment']]->project_id, 'team_id' => $world[$record['environment']]->project->team_id]
                : ['type' => 'server', 'server_id' => $world[$record['server']]->id, 'team_id' => $world[$record['server']]->team_id];

            return SharedEnvironmentVariable::create(['key' => $record['name'], 'value' => 'matrix', ...$scope]);
        case 'tag':
            $tag = Tag::create(['name' => $record['name'], 'team_id' => $world["team:{$record['team']}"]->id]);
            if (isset($record['resource'])) {
                $world[$record['resource']]->tags()->attach($tag->id);
            }

            return $tag;
        case 'private_key':
            $teamId = $world["team:{$record['team']}"]->id;
            $key = PrivateKey::query()->where('team_id', $teamId)->first();
            if ($key !== null) {
                $key->forceFill(['uuid' => $record['uuid']])->saveQuietly();

                return $key;
            }

            return PrivateKey::factory()->create(['team_id' => $teamId, 'uuid' => $record['uuid'], 'name' => $name]);
        case 'github_app':
            $teamId = $world["team:{$record['team']}"]->id;

            return GithubApp::forceCreate([
                'uuid' => $record['uuid'],
                'name' => $name,
                'html_url' => 'https://github.com',
                'api_url' => 'https://api.github.com',
                'team_id' => $teamId,
                'is_public' => false,
                'is_system_wide' => false,
                'app_id' => $record['app_id'] ?? null,
                'installation_id' => $record['installation_id'] ?? null,
                'private_key_id' => isset($record['app_id']) ? PrivateKey::query()->where('team_id', $teamId)->value('id') : null,
            ]);
        case 'gitlab_app':
        case 'gitea_app':
            $model = $record['type'] === 'gitlab_app' ? GitlabApp::class : GiteaApp::class;

            return $model::forceCreate([
                'uuid' => $record['uuid'],
                'name' => $name,
                'api_url' => $record['type'] === 'gitlab_app' ? 'https://gitlab.com/api/v4' : 'https://gitea.com/api/v1',
                'html_url' => $record['type'] === 'gitlab_app' ? 'https://gitlab.com' : 'https://gitea.com',
                'custom_user' => 'git',
                'custom_port' => 22,
                'team_id' => $world["team:{$record['team']}"]->id,
                'access_token' => $record['access_token'] ?? null,
                'is_public' => false,
                'is_system_wide' => false,
            ]);
        case 'failed_job':
            // The sync connection drops the payload of a retry.
            DB::table('failed_jobs')->insert(['uuid' => $record['uuid'], 'connection' => 'sync', 'queue' => 'default', 'payload' => '{}', 'exception' => 'It failed.', 'failed_at' => now()]);

            return $record['uuid'];
        case 'route_value':
            return $record['value'];
        case 'config_link':
            return EnvironmentConfigLink::forceCreate([
                'uuid' => $record['uuid'],
                'environment_id' => $world[$record['environment']]->id,
                'mode' => EnvironmentConfigLink::MODE_API,
                'file_path' => 'coolify.json',
                'auto_apply' => true,
            ]);
        case 'config_revision':
            return EnvironmentConfigRevision::forceCreate([
                'uuid' => $record['uuid'],
                'link_id' => $world[$record['link']]->id,
                'trigger' => 'api',
                'status' => $record['status'],
                'file_hash' => 'matrix',
                'state_hash' => 'matrix',
                'format_version' => 1,
                'file_contents' => '{"version":1,"resources":{}}',
                'plan' => ['changes' => [['key' => 'old', 'kind' => 'remove']]],
            ]);
    }

    throw new InvalidArgumentException("Unknown fixture type {$record['type']}");
}

/**
 * The route key of each `{name}` in the path: the uuid, or the attribute in `key`.
 *
 * @param  array<string, mixed>  $world
 */
function authzMatrixPath(string $path, array $world): string
{
    $records = authzMatrix()['fixture']['records'];

    return preg_replace_callback('/\{(\w+)\}/', function (array $match) use ($world, $records): string {
        $record = $world[$match[1]];
        if (! $record instanceof Model) {
            return (string) $record;
        }

        return (string) $record->getAttribute($records[$match[1]]['key'] ?? 'uuid');
    }, $path);
}

/**
 * Replaces `{session_team}` in the body with the id of the session team of the actor, and `{name}` with the route key
 * of a record.
 *
 * @param  array<string, mixed>  $body
 * @param  array{user: ?User, team: ?Team, token: ?string}  $actor
 * @param  array<string, mixed>  $world
 * @return array<string, mixed>
 */
function authzMatrixBody(array $body, array $actor, array $world): array
{
    array_walk_recursive($body, function (mixed &$value) use ($actor, $world): void {
        if ($value === '{session_team}') {
            $value = $actor['team']?->id;
        } elseif (is_string($value) && preg_match('/^\{(\w+)\}$/', $value, $match) === 1 && isset($world[$match[1]])) {
            $value = authzMatrixPath($value, $world);
        }
    });

    return $body;
}

/**
 * @param  array<string, mixed>  $world
 * @return array{user: ?User, team: ?Team, token: ?string}
 */
function authzMatrixActor(string $name, array $world): array
{
    $definition = authzMatrix()['actors'][$name];
    if ($definition === []) {
        return ['user' => null, 'team' => null, 'token' => null];
    }

    if (isset($definition['token_of'])) {
        $base = authzMatrixActor($definition['token_of'], $world);
        $user = $base['user'];
        $team = $base['team'];
    } else {
        $team = $definition['team'] === 'root' ? authzMatrixRootTeam() : $world["team:{$definition['team']}"];
        $user = User::factory()->create();
        $grants = isset($definition['grants']) ? json_encode(authzMatrixGrants($definition['grants'], $world)) : null;
        $team->members()->attach($user->id, ['role' => $definition['role'], 'access' => $grants]);
    }

    $token = null;
    if (isset($definition['token'])) {
        $newToken = $user->createToken("matrix-{$name}", $definition['token'], null, $team->id);
        if (isset($definition['token_scopes'])) {
            $newToken->accessToken->forceFill(['scopes' => authzMatrixGrants($definition['token_scopes'], $world)])->save();
        }
        $token = $newToken->plainTextToken;
    }

    $sessionTeam = $team;
    if (($definition['session_team'] ?? null) === 'own') {
        $sessionTeam = Team::factory()->create(['name' => "{$name} own team", 'show_boarding' => false]);
        $sessionTeam->members()->attach($user->id, ['role' => 'owner']);
    }

    return ['user' => $user->fresh(), 'team' => $sessionTeam, 'token' => $token];
}

function authzMatrixRootTeam(): Team
{
    return Team::find(0) ?? Team::forceCreate(['id' => 0, 'name' => 'Root Team', 'personal_team' => true, 'show_boarding' => false]);
}

/**
 * @param  list<array{scope: string, target?: string, levels?: list<string>}>  $grants
 * @param  array<string, mixed>  $world
 * @return list<array<string, mixed>>
 */
function authzMatrixGrants(array $grants, array $world): array
{
    return array_map(fn (array $grant): array => array_filter([
        'scope' => $grant['scope'],
        'uuid' => isset($grant['target']) ? $world[$grant['target']]->uuid : null,
        'levels' => $grant['levels'] ?? null,
    ], fn ($value) => $value !== null), $grants);
}

/**
 * Maps an answer to a result of the matrix. A page that sends a signed-in user to the dashboard refused the user.
 *
 * @param  array<string, mixed>  $operation
 */
function authzMatrixOutcome(int $status, ?string $location, string $content, array $operation, string $kind): string
{
    $redirectPath = $location === null ? null : (parse_url($location, PHP_URL_PATH) ?? '/');

    return match (true) {
        $kind === 'api' && $status === 401, $kind === 'page' && $redirectPath === '/login' => 'login',
        $status === 403, $kind === 'page' && $redirectPath === '/' => '403',
        $status === 404 => '404',
        $status === (int) ($operation['allow'] ?? 200) => 'allow',
        default => "unexpected {$status}: ".($location ?? '').mb_substr($content, 0, 300),
    };
}

/*
 * The runner of the PHP cells of the matrix. The cells are split over six files in
 * tests/Feature/AuthorizationMatrix/, one bucket for each:
 *   file = crc32(operation) % 6.
 * The bucket of an operation does not change when rows or actors are added.
 */

/**
 * The file of each bucket, in bucket order.
 *
 * @return array<string, int>
 */
function authzMatrixFileNames(): array
{
    return [
        'AlphaTest.php' => 0,
        'BetaTest.php' => 1,
        'DeltaTest.php' => 2,
        'EpsilonTest.php' => 3,
        'SigmaTest.php' => 4,
        'TauTest.php' => 5,
    ];
}

/**
 * The PHP cells of the matrix that belong to one file, by cell name.
 *
 * @return Closure(): Generator<string, array{0: int, 1: string, 2: string}>
 */
function authzMatrixCells(string $file): Closure
{
    $files = authzMatrixFileNames();
    if (! isset($files[$file])) {
        throw new InvalidArgumentException("Unknown matrix file {$file}");
    }
    $bucket = $files[$file];

    return function () use ($bucket): Generator {
        foreach (authzMatrix()['operations'] as $index => $operation) {
            if (! in_array('php', $operation['runtimes'] ?? ['php'], true) || crc32($operation['operation']) % 6 !== $bucket) {
                continue;
            }
            foreach ($operation['expect'] as $actor => $expected) {
                yield "{$operation['operation']} | {$actor}" => [$index, $actor, (string) $expected];
            }
        }
    };
}

/**
 * The setup of each PHP cell test.
 *
 * @return Closure(): void
 */
function authzMatrixBeforeEach(): Closure
{
    return function (): void {
        config([
            'cache.default' => 'array',
            'session.driver' => 'array',
            'app.maintenance.store' => 'array',
        ]);
        Cache::flush();
        Server::flushIdentityMap();
        InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(['id' => 0], ['is_api_enabled' => true]));

        Queue::fake();
        Bus::fake();
        Notification::fake();
        Mail::fake();
        Http::fake();
        fakeRemoteProcesses([]);
    };
}

function authzMatrixAssertCell(int $index, string $actorName, string $expected): void
{
    $operation = authzMatrix()['operations'][$index];
    if ($operation['instance']['transactional_email'] ?? false) {
        InstanceSettings::find(0)->forceFill(['smtp_enabled' => true, 'smtp_host' => 'smtp.matrix.invalid', 'smtp_port' => 587, 'smtp_from_address' => 'coolify@matrix.invalid', 'smtp_from_name' => 'Coolify'])->save();
    }
    $world = authzMatrixBuildFixture(authzMatrix()['fixture']);
    $actor = authzMatrixActor($actorName, $world);

    [$verb, $target] = explode(' ', $operation['operation'], 2);
    $body = authzMatrixBody($operation['body'] ?? [], $actor, $world);
    $actual = match (true) {
        $verb === 'ui' => authzMatrixRunUiAction($target, $actor, $world),
        str_starts_with($target, '/api/') => authzMatrixResult(authzMatrixSendApi($verb, authzMatrixPath($target, $world), $body, $actor), $operation, 'api'),
        default => authzMatrixResult(authzMatrixSendPage($verb, authzMatrixPath($target, $world), $body, $actor), $operation, 'page'),
    };

    expect($actual)->toBe($expected);
}

function authzMatrixAssertEachCellInOneFile(): void
{
    $files = array_map('basename', glob(__DIR__.'/../Feature/AuthorizationMatrix/*Test.php') ?: []);
    $expectedFiles = array_keys(authzMatrixFileNames());
    sort($files);
    sort($expectedFiles);
    expect($files)->toBe($expectedFiles);

    $seen = [];
    foreach ($expectedFiles as $file) {
        foreach (authzMatrixCells($file)() as $name => $cell) {
            $seen[$name] = ($seen[$name] ?? 0) + 1;
        }
    }
    $missing = [];
    $twice = [];
    foreach (authzMatrix()['operations'] as $operation) {
        if (! in_array('php', $operation['runtimes'] ?? ['php'], true)) {
            continue;
        }
        foreach ($operation['expect'] as $actor => $expected) {
            $name = "{$operation['operation']} | {$actor}";
            $count = $seen[$name] ?? 0;
            if ($count === 0) {
                $missing[] = $name;
            } elseif ($count > 1) {
                $twice[] = $name;
            }
        }
    }
    expect($missing)->toBe([], 'Cells in no file: '.implode(', ', array_slice($missing, 0, 5)));
    expect($twice)->toBe([], 'Cells in more than one file: '.implode(', ', array_slice($twice, 0, 5)));
}

/**
 * @param  array<string, mixed>  $body
 * @param  array{user: ?User, team: ?Team, token: ?string}  $actor
 */
function authzMatrixSendApi(string $method, string $path, array $body, array $actor): TestResponse
{
    $request = test();
    if ($actor['token'] !== null) {
        $request = $request->withToken($actor['token']);
    }

    return $request->json($method, $path, $body);
}

/**
 * @param  array<string, mixed>  $body
 * @param  array{user: ?User, team: ?Team, token: ?string}  $actor
 */
function authzMatrixSendPage(string $method, string $path, array $body, array $actor): TestResponse
{
    if ($actor['user'] !== null) {
        test()->actingAs($actor['user']);
        session(['currentTeam' => $actor['team']]);
        if ($method !== 'GET') {
            return test()->json($method, $path, $body);
        }
    }

    return test()->call($method, $path, $body);
}

/**
 * @param  array<string, mixed>  $operation
 */
function authzMatrixResult(TestResponse $response, array $operation, string $kind): string
{
    return authzMatrixOutcome($response->getStatusCode(), $response->isRedirect() ? $response->headers->get('Location') : null, (string) $response->getContent(), $operation, $kind);
}

/**
 * @param  array{user: ?User, team: ?Team, token: ?string}  $actor
 * @param  array<string, mixed>  $world
 */
function authzMatrixRunUiAction(string $key, array $actor, array $world): string
{
    [$run, $effectHappened] = match ($key) {
        'instance.upgrade' => [
            fn () => Livewire::test(Upgrade::class)->call('upgrade'),
            fn (): bool => Bus::dispatchedAfterResponse(CallQueuedClosure::class)->isNotEmpty(),
        ],
        'help.send-feedback' => [
            fn () => Livewire::test(Help::class)->set('subject', 'Matrix subject')->set('description', 'Matrix feedback description')->call('submit'),
            fn (): bool => Http::recorded()->isNotEmpty(),
        ],
        'server.sentinel.toggle-build-server' => [
            function () use ($world) {
                $world['server']->settings->forceFill(['server_role' => 'build', 'is_build_server' => true])->saveQuietly();
                // The component refuses in mount(); without this, Livewire renders the refusal as a 403 page.
                test()->withoutExceptionHandling();
                Livewire::test(ServerSentinel::class, ['server' => $world['server']->fresh()])->call('toggleBuildServerSentinel');
            },
            fn (): bool => (bool) $world['server']->settings()->value('is_build_server_sentinel_enabled'),
        ],
        'database.stop' => [
            fn () => Livewire::test(DatabaseHeading::class, ['database' => $world['database']])->call('stop'),
            fn (): bool => Bus::dispatched(JobDecorator::class, fn (JobDecorator $job): bool => $job->getAction() instanceof StopDatabase)->isNotEmpty(),
        ],
    };

    test()->actingAs($actor['user']);
    session(['currentTeam' => $actor['team']]);

    try {
        $run();
    } catch (AuthorizationException) {
        return '403';
    } catch (ModelNotFoundException) {
        return '404';
    } catch (HttpException $exception) {
        return (string) $exception->getStatusCode();
    }

    return $effectHappened() ? 'allow' : '403';
}
