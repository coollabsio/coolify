<?php

use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\CloudProviderToken;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledTask;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Route;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true, 'is_nodes_enabled' => true]);
    $this->team = Team::factory()->create();
    $user = User::factory()->create();
    $this->team->members()->attach($user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);
    $this->withToken($user->createToken('path-identifier', ['*'])->plainTextToken);
});

it('reads the server of the path when the query or the body names another server', function (string $path, string $field) {
    [$server, $other] = collect(['192.0.2.10', '192.0.2.11'])
        ->map(fn (string $ip) => Server::factory()->create(['team_id' => $this->team->id, 'ip' => $ip]));

    $this->getJson("/api/v1/servers/{$server->uuid}{$path}?uuid={$other->uuid}")
        ->assertOk()
        ->assertJsonPath($field, $server->ip);
})->with([
    'server' => ['', 'ip'],
    'Cloudflare tunnel' => ['/cloudflare-tunnel', 'ip'],
]);

it('reads the project of the path when the query names another project', function () {
    [$project, $other] = Project::factory()->count(2)->create(['team_id' => $this->team->id]);

    $this->getJson("/api/v1/projects/{$project->uuid}?uuid={$other->uuid}")->assertOk()->assertJsonPath('uuid', $project->uuid);
});

it('deletes the environment of the path when the body names another one', function () {
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    [$environment, $other] = Environment::factory()->count(2)->create(['project_id' => $project->id]);

    $this->deleteJson("/api/v1/projects/{$project->uuid}/environments/{$environment->uuid}", ['environment_name_or_uuid' => $other->uuid])->assertOk();

    expect($environment->fresh())->toBeNull()->and($other->fresh())->not->toBeNull();
});

/**
 * Creates one record for each type of path identifier.
 *
 * @return array<string, array<string, string>> the identifiers by path parameter, for each first segment of the path
 */
function pathIdentifierRecords(Team $team): array
{
    $key = PrivateKey::factory()->create(['team_id' => $team->id]);
    $server = Server::factory()->create(['team_id' => $team->id, 'private_key_id' => $key->id]);
    $server->settings->forceFill(['is_reachable' => true, 'is_usable' => true])->saveQuietly();
    $destination = $server->standaloneDockers()->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $placement = ['environment_id' => $environment->id, 'destination_id' => $destination->id, 'destination_type' => $destination->getMorphClass()];

    $application = Application::factory()->create($placement);
    ApplicationPreview::create(['application_id' => $application->id, 'pull_request_id' => 7, 'pull_request_html_url' => 'https://git.example.com/pull/7']);
    $service = Service::factory()->create([...$placement, 'server_id' => $server->id]);
    $serviceApplication = ServiceApplication::create(['service_id' => $service->id, 'name' => 'web', 'image' => 'nginx']);
    $database = StandalonePostgresql::create([...$placement, 'name' => 'database', 'postgres_password' => 'password', 'image' => 'postgres:16', 'status' => 'running:healthy']);
    $backup = ScheduledDatabaseBackup::create(['team_id' => $team->id, 'frequency' => 'daily', 'database_id' => $database->id, 'database_type' => $database->getMorphClass()]);
    $execution = ScheduledDatabaseBackupExecution::create(['scheduled_database_backup_id' => $backup->id, 'status' => 'success', 'filename' => '/backup.dmp', 'database_name' => 'postgres']);
    $s3 = S3Storage::create(['name' => 'Backups', 'region' => 'us-east-1', 'key' => 'key', 'secret' => 'secret', 'bucket' => 'backups', 'endpoint' => 'https://s3.example.com', 'team_id' => $team->id]);

    $volume = fn (Model $resource): string => LocalPersistentVolume::create([
        'name' => "{$resource->uuid}-data", 'mount_path' => '/data', 'resource_id' => $resource->id, 'resource_type' => $resource->getMorphClass(),
    ])->uuid;
    $task = fn (array $owner): string => ScheduledTask::factory()->create(['team_id' => $team->id, ...$owner])->uuid;

    return [
        'applications' => ['uuid' => $application->uuid, 'pull_request_id' => '7', 'storage_uuid' => $volume($application), 'task_uuid' => $task(['application_id' => $application->id])],
        'cloud-tokens' => ['uuid' => CloudProviderToken::factory()->create(['team_id' => $team->id])->uuid],
        'databases' => ['uuid' => $database->uuid, 'storage_uuid' => $volume($database), 'scheduled_backup_uuid' => $backup->uuid, 'execution_uuid' => $execution->uuid],
        'projects' => ['uuid' => $project->uuid, 'environment_name_or_uuid' => $environment->uuid],
        's3-storages' => ['uuid' => $s3->uuid],
        'security' => ['uuid' => $key->uuid],
        'servers' => ['uuid' => $server->uuid],
        'services' => ['uuid' => $service->uuid, 'storage_uuid' => $volume($serviceApplication), 'task_uuid' => $task(['service_id' => $service->id])],
        'teams' => ['id' => (string) $team->id],
    ];
}

it('does not find a record that only the query names, on every route', function () {
    Queue::fake();
    Bus::fake();
    Http::fake();
    fakeRemoteProcesses([]);
    config(['api.rate_limit' => 100000]);
    $records = pathIdentifierRecords($this->team);

    // The answer in a transaction that is rolled back, so that one route cannot change the records of the next one.
    $answer = function (string $method, string $url): array {
        DB::beginTransaction();
        $response = $this->json($method, $url, str_ends_with(strtok($url, '?'), '/backups') ? ['frequency' => 'daily'] : ['name' => 'valid name']);
        DB::rollBack();
        Server::flushIdentityMap();

        return [$response->status(), $response->json()];
    };

    $checked = 0;
    $changedAnswers = [];
    foreach (Route::getRoutes() as $route) {
        $segments = explode('/', $route->uri());
        $identifiers = $records[$segments[2] ?? ''] ?? [];
        if (! str_starts_with($route->uri(), 'api/v1/')) {
            continue;
        }

        foreach (array_intersect($route->parameterNames(), array_keys($identifiers)) as $parameter) {
            $method = $route->methods()[0];
            $values = [...$identifiers, $parameter => '999999'];
            $path = '/'.preg_replace_callback('/\{(\w+)\??\}/', fn (array $match): string => $values[$match[1]] ?? '999999', $route->uri());

            $path .= str_ends_with($path, '/logs') ? '?sub_service_name=web&' : '?';

            $withoutQuery = $answer($method, $path);
            $withQuery = $answer($method, "{$path}{$parameter}={$identifiers[$parameter]}");
            $refusesField = $withQuery[0] === 422 && ($withQuery[1]['errors'][$parameter] ?? null) === ['This field is not allowed.'];

            $checked++;
            if ($withQuery !== $withoutQuery && ! $refusesField) {
                $changedAnswers[] = "{$method} {$route->uri()} ({$parameter}): {$withoutQuery[0]} -> {$withQuery[0]}";
            }
        }
    }

    expect($changedAnswers)->toBe([])->and($checked)->toBeGreaterThan(200);
});
