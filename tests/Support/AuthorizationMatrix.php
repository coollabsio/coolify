<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentConfigRevision;
use App\Models\GiteaApp;
use App\Models\GitlabApp;
use App\Models\IntegrationToken;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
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
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\DB;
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
        default => "unexpected {$status}: ".mb_substr($content, 0, 300),
    };
}
