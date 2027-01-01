<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledTask;
use App\Models\ScheduledTaskExecution;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\User;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

/** Check a server and its target instance, and start the transfer of the server. */
return [
    'fixtures' => function (object $f): void {
        $key = PrivateKey::factory()->create(['team_id' => $f->team->id, 'uuid' => 'store-key', 'name' => 'Key']);
        $number = 10;
        foreach (['moved', 'busy', 'plain', 'long', 'late', 'archive'] as $name) {
            $server = Server::factory()->create(['uuid' => "store-$name", 'team_id' => $f->team->id, 'name' => $name, 'ip' => '10.0.1.'.$number++, 'private_key_id' => $key->id]);
            $server->settings->update(['is_reachable' => true, 'is_usable' => true]);
            $f->servers[$name] = $server;
        }
        $state = fn (string $name, array $metadata) => $f->servers[$name]->forceFill(['server_metadata' => $metadata])->save();
        $state('archive', ['transfer' => ['status' => 'transferred']]);
        $place = fn (string $name, ?Environment $environment = null): array => ['environment_id' => ($environment ?? $f->environment)->id, 'destination_id' => $f->servers[$name]->standaloneDockers()->firstOrFail()->id, 'destination_type' => StandaloneDocker::class];

        // Two applications share a system-wide GitHub App. One of them has its main destination on another server.
        $github = GithubApp::forceCreate(['uuid' => 'system-github', 'name' => "Acme's", 'team_id' => 0, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'is_system_wide' => true]);
        $team = GithubApp::forceCreate(['uuid' => 'team-github', 'name' => 'Team', 'team_id' => $f->team->id, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com']);
        $gitlab = GitlabApp::forceCreate(['uuid' => 'system-gitlab', 'name' => 'GitLab', 'team_id' => 0, 'api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com', 'is_system_wide' => true]);
        $from = fn (Model $source): array => ['source_id' => $source->id, 'source_type' => $source::class];
        Application::factory()->create($place('moved') + $from($github) + ['uuid' => 'moved-app', 'name' => 'first']);
        $extra = Application::factory()->create($place('plain') + $from($github) + ['uuid' => 'moved-extra', 'name' => 'second']);
        DB::table('additional_destinations')->insert(['application_id' => $extra->id, 'server_id' => $f->servers['moved']->id, 'standalone_docker_id' => $f->servers['moved']->standaloneDockers()->firstOrFail()->id, 'status' => 'running']);
        Application::factory()->create($place('moved') + $from($gitlab) + ['uuid' => 'moved-gitlab', 'name' => 'third']);
        Application::factory()->create($place('moved') + $from($team) + ['uuid' => 'moved-team', 'name' => 'fourth']);
        // Another project has one resource on each server, and a third one has all on the moved server.
        $split = Project::factory()->create(['uuid' => 'split', 'team_id' => $f->team->id, 'name' => 'Another']);
        $environments = [$split->environments()->firstOrFail(), Environment::create(['name' => 'staging', 'project_id' => $split->id])];
        Fixtures::database($f, 'redis', $place('moved', $environments[0]) + ['uuid' => 'split-redis', 'name' => 'redis']);
        Fixtures::database($f, 'mysql', $place('plain', $environments[1]) + ['uuid' => 'split-mysql', 'name' => 'mysql']);
        Service::factory()->create($place('moved', $f->elsewhere->environments()->firstOrFail()) + ['uuid' => 'whole-service', 'name' => 'whole', 'server_id' => $f->servers['moved']->id]);

        // Everything that can run on the server, with runs that do not count.
        $app = Application::factory()->create($place('busy') + ['uuid' => 'busy-app', 'name' => 'busy']);
        $service = Service::factory()->create($place('busy') + ['uuid' => 'busy-service', 'name' => 'busy', 'server_id' => $f->servers['busy']->id]);
        $web = ServiceApplication::forceCreate(['service_id' => $service->id, 'uuid' => 'busy-web', 'name' => 'web', 'image' => 'nginx', 'status' => 'running']);
        $data = ServiceDatabase::forceCreate(['service_id' => $service->id, 'uuid' => 'busy-data', 'name' => 'data', 'status' => 'running']);
        $part = ServiceDatabase::forceCreate(['application_id' => $app->id, 'uuid' => 'busy-part', 'name' => 'part', 'status' => 'running']);
        $database = Fixtures::database($f, 'postgresql', $place('busy') + ['uuid' => 'busy-postgres', 'name' => 'postgres']);
        $deleted = Fixtures::database($f, 'mariadb', $place('busy') + ['uuid' => 'busy-deleted', 'name' => 'deleted']);
        foreach (['queued', 'in_progress', 'finished'] as $status) {
            ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::forceCreate(['application_id' => (string) $app->id, 'deployment_uuid' => "deployment-$status", 'pull_request_id' => 0, 'status' => $status,
                'server_id' => $f->servers['busy']->id, 'server_name' => 'busy', 'application_name' => 'busy', 'destination_id' => '1', 'commit' => 'HEAD', 'logs' => '[]']));
        }
        $runs = function (string $model, string $column, Model $schedule): void {
            foreach (['running', 'success'] as $status) {
                $model::forceCreate(['uuid' => "$status-$schedule->uuid", $column => $schedule->id, 'status' => $status]);
            }
            $old = $model::forceCreate(['uuid' => "old-$schedule->uuid", $column => $schedule->id, 'status' => 'running']);
            $model::query()->whereKey($old->id)->update(['created_at' => now()->subDays(2)]);
        };
        foreach ([$data, $part, $database, $deleted, $f->database] as $owner) {
            $runs(ScheduledDatabaseBackupExecution::class, 'scheduled_database_backup_id', ScheduledDatabaseBackup::forceCreate(['uuid' => "backup-$owner->uuid", 'team_id' => $f->team->id, 'frequency' => 'daily', 'database_type' => $owner::class, 'database_id' => $owner->id]));
        }
        foreach ([$app, $web, $data, $part, $database, $deleted, $f->application] as $owner) {
            $volume = LocalPersistentVolume::create(['name' => "$owner->uuid-data", 'mount_path' => '/extra', 'resource_id' => $owner->id, 'resource_type' => $owner::class]);
            $file = LocalFileVolume::withoutEvents(fn () => LocalFileVolume::forceCreate(['uuid' => "file-$owner->uuid", 'fs_path' => '/data/x', 'mount_path' => '/x', 'content' => 'x', 'resource_id' => $owner->id, 'resource_type' => $owner::class]));
            foreach ([$volume, $file] as $backupable) {
                $runs(ScheduledVolumeBackupExecution::class, 'scheduled_volume_backup_id', ScheduledVolumeBackup::forceCreate(['uuid' => 'volume-'.class_basename($backupable)."-$owner->uuid", 'team_id' => $f->team->id, 'frequency' => 'daily', 'backupable_type' => $backupable::class, 'backupable_id' => $backupable->id]));
            }
        }
        foreach ([['application_id' => $app->id], ['service_id' => $service->id], ['application_id' => $f->application->id]] as $i => $owner) {
            $task = ScheduledTask::forceCreate($owner + ['uuid' => "task-$i", 'name' => 'task', 'command' => 'true', 'frequency' => 'daily', 'team_id' => $f->team->id]);
            foreach (['running', 'success'] as $status) {
                ScheduledTaskExecution::forceCreate(['uuid' => "$status-$task->uuid", 'scheduled_task_id' => $task->id, 'status' => $status]);
            }
        }
        DB::table('standalone_mariadbs')->where('id', $deleted->id)->update(['deleted_at' => now()]);

        $f->user->teams()->updateExistingPivot($f->team->id, ['role' => 'owner']);
        $admin = User::factory()->create(['name' => 'Admin', 'email' => 'admin@example.com']);
        $admin->teams()->attach($f->team, ['role' => 'admin']);
        $f->tokens['admin'] = $admin->createToken('admin', ['root'], teamId: $f->team->id)->plainTextToken;
        $f->tokens['sensitive'] = $f->user->createToken('sensitive', ['write', 'read:sensitive', 'deploy'], teamId: $f->team->id)->plainTextToken;
        $f->tokens['nodeploy'] = $f->user->createToken('nodeploy', ['write', 'read:sensitive'], teamId: $f->team->id)->plainTextToken;
        $token = $f->user->createToken('server', ['root'], teamId: $f->team->id);
        $token->accessToken->update(['scopes' => [['scope' => 'server', 'uuid' => 'store-plain']]]);
        $f->tokens['server'] = $token->plainTextToken;
    },
    'run' => function (object $f, Calls $call): void {
        config()->set('constants.coolify.self_hosted', true);
        Cache::flush();
        $path = fn (string $name): string => "/api/v1/servers/store-$name/migrate";
        $body = ['target_url' => 'https://target.example.com', 'target_token' => '1|store-target-token'];
        $answers = fn (int $status, mixed $json) => $call->outside(http: [['match' => 'import/check', 'status' => $status, 'body' => is_string($json) ? $json : json_encode($json)]]);
        $good = ['message' => 'ok', 'checks' => [['label' => 'the team can have one more server', 'ok' => true, 'message' => null]], 'missing_system_sources' => ['github' => [], 'gitlab' => []]];

        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'write' => 403, 'nodeploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'server' => 403, 'admin' => 403, 'foreign' => 404] as $role => $status) {
            $call('POST', $path('plain'), $body, $status, $role);
        }
        $call('POST', $path('missing'), $body, 404);
        foreach ([null, '{"target_url":', []] as $invalid) {
            $call('POST', $path('plain'), $invalid, 400);
        }
        foreach ([
            ['x' => 1], ['target_url' => 'https://target.example.com'], ['target_token' => ['a']] + $body, ['target_url' => 'target'] + $body, ['uuid' => 'store-busy'] + $body,
            ['target_url' => 'http://target.example.com'] + $body, ['target_url' => 'https://10.0.0.1'] + $body, ['target_url' => 'https://localhost'] + $body, ['target_token' => 'Bearer  '] + $body,
        ] as $invalid) {
            $call('POST', $path('plain'), $invalid, 422);
        }

        // The target refuses
        foreach ([[404, ['message' => 'Not found.']], [401, ['message' => 'Unauthenticated.']], [403, ['message' => 'Missing required permissions: postgres://u:store-secret@db']], [403, '<html>'], [500, 'x'], [200, ['message' => 'odd']], [302, ['checks' => []]],
            [422, ['message' => 'no', 'checks' => [['label' => 'one', 'ok' => false, 'message' => 'Mail admin@example.com.'], ['ok' => 1, 'message' => 5], ['label' => 7, 'ok' => 0], 'text', []]]], [422, ['checks' => ['a' => ['label' => 'named', 'ok' => false, 'message' => 'Named.']]]]] as [$status, $json]) {
            $answers($status, $json);
            $call('POST', $path('plain'), $body, 422);
        }
        // The server is not ready
        $call->outside(ssh: [['match' => '', 'exit_code' => 255, 'stderr' => 'Connection refused.']], http: [['match' => 'import/check', 'status' => 200, 'body' => json_encode($good)]]);
        $call('POST', $path('plain'), $body, 422);
        $answers(200, $good);
        foreach (['busy', 'archive'] as $name) {
            $call('POST', $path($name), $body, 422);
        }

        // The transfer starts
        $answers(200, ['missing_system_sources' => ['github' => ['system-github', 'other', 5], 'gitlab' => 'system-gitlab']] + $good);
        $call('POST', $path('moved'), ['target_url' => ' https://target.example.com/path/ ', 'target_token' => 'bearer 1|store-target-token'], 202, 'sensitive');
        $call('POST', $path('moved'), $body, 422);
        $answers(200, ['checks' => array_map(fn (int $i): array => ['label' => "check $i ".str_repeat('é', 1500), 'ok' => true], range(1, 120))] + $good);
        $call('POST', $path('long'), $body, 202);
        $answers(200, ['missing_system_sources' => 'x'] + $good);
        foreach ([[1700, 422], [1900, 202]] as [$age, $status]) {
            $f->servers['late']->fresh()->forceFill(['server_metadata' => ['os' => 'debian', 'migration' => ['status' => 'running', 'started_at' => now()->subSeconds($age)->toIso8601String()]]])->save();
            $call('POST', $path('late'), $body, $status);
        }

        // On Coolify Cloud each start with a failed login counts.
        config()->set('constants.coolify.self_hosted', false);
        Cache::flush();
        InstanceSettings::query()->update(['server_validation_max_failures_per_ip' => 1]);
        $answers(401, []);
        $call('POST', $path('plain'), $body, 422);
        $call->outside(ssh: [['match' => '', 'exit_code' => 255, 'stderr' => 'Connection refused.']], http: [['match' => 'import/check', 'status' => 401]]);
        $call('POST', $path('plain'), $body, 422);
        $call('POST', $path('plain'), $body, 429);
        config()->set('constants.coolify.self_hosted', true);

        // The server of Coolify itself
        $answers(200, $good);
        $f->instanceServer = Server::factory()->create(['id' => 0, 'uuid' => 'root-server', 'team_id' => 0, 'name' => 'localhost', 'ip' => 'host.docker.internal', 'private_key_id' => PrivateKey::query()->firstOrFail()->id]);
        $call('POST', '/api/v1/servers/root-server/migrate', $body, 403, 'instance');
        $f->instanceAdmin->teams()->updateExistingPivot(0, ['role' => 'owner']);
        Cache::flush();
        $call('POST', '/api/v1/servers/root-server/migrate', $body, 422, 'instance');
    },
];
