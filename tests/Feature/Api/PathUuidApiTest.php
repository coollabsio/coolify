<?php

use App\Models\Application;
use App\Models\CloudProviderToken;
use App\Models\Environment;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledTask;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

beforeEach(function () {
    Queue::fake();
    config()->set('app.maintenance.store', 'array');
    config()->set('cache.default', 'array');
    InstanceSettings::query()->whereKey(0)->exists() || InstanceSettings::forceCreate(['id' => 0]);
    InstanceSettings::query()->whereKey(0)->update(['is_api_enabled' => true]);

    $this->team = Team::factory()->create(['show_boarding' => false]);
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = $this->server->standaloneDockers()->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
    $placement = [
        'environment_id' => $this->environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ];
    $this->application = Application::factory()->create($placement);
    $this->service = Service::factory()->create([...$placement, 'server_id' => $this->server->id]);
    $this->database = StandalonePostgresql::create([
        ...$placement,
        'name' => 'db',
        'postgres_user' => 'postgres',
        'postgres_password' => 'password',
        'postgres_db' => 'db',
        'image' => 'postgres:17',
    ]);
    $this->backup = ScheduledDatabaseBackup::create([
        'frequency' => '0 0 * * *',
        'save_s3' => false,
        'database_type' => $this->database->getMorphClass(),
        'database_id' => $this->database->id,
        'team_id' => $this->team->id,
    ]);
    $this->task = ScheduledTask::factory()->create(['team_id' => $this->team->id, 'application_id' => $this->application->id]);
    $this->privateKey = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $this->cloudToken = CloudProviderToken::factory()->create(['team_id' => $this->team->id]);
    $source = ['team_id' => $this->team->id, 'is_public' => false];
    $this->githubApp = GithubApp::create([...$source, 'name' => 'path-github', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com']);
    $this->gitlabApp = GitlabApp::create([...$source, 'name' => 'path-gitlab', 'api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com']);
    $this->giteaApp = GiteaApp::create([...$source, 'name' => 'path-gitea', 'api_url' => 'https://gitea.example.com/api/v1', 'html_url' => 'https://gitea.example.com']);
    $this->storage = S3Storage::create([
        'name' => 'backups',
        'region' => 'us-east-1',
        'key' => 'key',
        'secret' => 'secret',
        'bucket' => 'backups',
        'endpoint' => 'https://1.1.1.1',
        'team_id' => $this->team->id,
        'is_usable' => true,
    ]);
});

test('an API endpoint takes the record only from the path', function (string $method, string $path, string $parameter, string $record) {
    $token = $this->owner->createToken('path-uuid', ['root'], null, $this->team->id)->plainTextToken;
    $path = preg_replace_callback('/\{(\w+)\}/', fn (array $match) => $this->{$match[1]}->uuid, $path);
    $uuid = $this->{$record}->uuid;

    $this->withToken($token)->json($method, "/api/v1/{$path}?{$parameter}={$uuid}")->assertNotFound();
    $this->withToken($token)->json($method, "/api/v1/{$path}", [$parameter => $uuid])->assertNotFound();

    expect($this->{$record}->fresh())->not->toBeNull();
})->with([
    'project' => ['DELETE', 'projects/unknown', 'uuid', 'project'],
    'environment' => ['DELETE', 'projects/{project}/environments/unknown', 'environment_name_or_uuid', 'environment'],
    'application' => ['GET', 'applications/unknown/envs', 'uuid', 'application'],
    'service' => ['DELETE', 'services/unknown', 'uuid', 'service'],
    'database' => ['DELETE', 'databases/unknown', 'uuid', 'database'],
    'database backup' => ['DELETE', 'databases/{database}/backups/unknown', 'scheduled_backup_uuid', 'backup'],
    'scheduled tasks of an application' => ['GET', 'applications/unknown/scheduled-tasks', 'uuid', 'application'],
    'scheduled task' => ['DELETE', 'applications/{application}/scheduled-tasks/unknown', 'task_uuid', 'task'],
    'private key' => ['DELETE', 'security/keys/unknown', 'uuid', 'privateKey'],
    'cloud token' => ['DELETE', 'cloud-tokens/unknown', 'uuid', 'cloudToken'],
    'S3 storage' => ['DELETE', 's3-storages/unknown', 'uuid', 'storage'],
]);

test('a page opens the record of its path when the query has another UUID', function (string $route, string $parameter, string $record) {
    $this->withoutVite()->actingAs($this->owner)
        ->get(route($route, [$parameter => $this->{$record}->uuid])."?{$parameter}=unknown")
        ->assertOk()
        ->assertSee($this->{$record}->name);
})->with([
    'server resources' => ['server.resources', 'server_uuid', 'server'],
    'server proxy' => ['server.proxy', 'server_uuid', 'server'],
    'dynamic proxy configurations' => ['server.proxy.dynamic-confs', 'server_uuid', 'server'],
    'proxy logs' => ['server.proxy.logs', 'server_uuid', 'server'],
    'Sentinel' => ['server.sentinel', 'server_uuid', 'server'],
    'Sentinel logs' => ['server.sentinel.logs', 'server_uuid', 'server'],
    'GitHub App' => ['source.github.show', 'github_app_uuid', 'githubApp'],
    'GitLab App' => ['source.gitlab.show', 'gitlab_app_uuid', 'gitlabApp'],
    'Gitea App' => ['source.gitea.show', 'gitea_app_uuid', 'giteaApp'],
    'S3 storage' => ['storage.show', 'storage_uuid', 'storage'],
]);
