<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\EnvironmentVariable;
use App\Models\GithubApp;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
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
use App\Models\SwarmDocker;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;
use Tests\Support\LaravelGoWrites\Support\Mcp;

/*
 * The MCP tools and resources that read records: success, filters, pages, refused arguments, and what each kind of token sees.
 */
return [
    'fixtures' => function (object $f): void {
        Mcp::fixtures($f);
        $f->team->update(['description' => 'Team <b>é</b> / "quoted"']);
        $f->project->update(['description' => 'All 100% of it']);
        $f->builder = Server::factory()->create(['uuid' => 'store-builder', 'team_id' => $f->team->id, 'name' => 'Builder', 'ip' => '10.0.0.9', 'description' => 'Builds']);
        $f->builder->settings->update(['is_reachable' => false, 'is_usable' => false, 'connection_timeout' => 22]);
        $f->swarm = Server::factory()->create(['uuid' => 'store-swarm', 'team_id' => $f->team->id, 'name' => 'swarm', 'ip' => '10.0.0.8']);
        $f->swarm->settings->update(['is_reachable' => true, 'is_usable' => false]);
        SwarmDocker::forceCreate(['uuid' => 'store-swarm-network', 'name' => 'swarm', 'network' => 'overlay', 'server_id' => $f->swarm->id]);

        $f->application->update(['status' => 'running:healthy', 'fqdn' => 'https://store.example.com:3000/shop,http://[2a01:4f8::1]:8080,,store.example.org', 'git_repository' => 'coollabsio/Examples',
            'description' => 'Shop', 'install_command' => 'npm i --token abc', 'custom_nginx_configuration' => base64_encode('server {}'), 'http_basic_auth_password' => 'basic-secret']);
        $f->compose = Application::factory()->create($f->location + ['uuid' => 'store-compose', 'name' => 'Compose_10%', 'status' => 'exited', 'build_pack' => 'dockercompose',
            'docker_compose_raw' => "services:\n  web:\n    image: nginx", 'docker_compose' => "services:\n  web:\n    image: nginx\n    environment:\n      LOCKED: locked-value", 'fqdn' => null]);
        $f->replicated = Application::factory()->create($f->location + ['uuid' => 'store-replicated', 'name' => 'replicated', 'status' => 'running:unhealthy', 'fqdn' => null]);
        $network = StandaloneDocker::forceCreate(['uuid' => 'store-builder-network', 'name' => 'second', 'network' => 'second', 'server_id' => $f->builder->id]);
        $f->replicated->additional_servers()->attach($f->builder->id, ['standalone_docker_id' => $network->id, 'status' => 'exited']);

        $f->service->update(['docker_compose_raw' => "services:\n  api:\n    image: nginx", 'docker_compose' => "services:\n  api:\n    image: nginx", 'description' => 'Stack']);
        ServiceApplication::forceCreate(['uuid' => 'store-part', 'name' => 'api', 'human_name' => 'API', 'service_id' => $f->service->id, 'status' => 'running:healthy', 'fqdn' => 'https://api.example.com', 'image' => 'nginx:1', 'ports' => '80', 'required_fqdn' => true, 'last_online_at' => '2026-01-02 03:04:05']);
        ServiceApplication::forceCreate(['uuid' => 'store-part-gone', 'name' => 'gone', 'service_id' => $f->service->id, 'status' => 'exited', 'is_removed_from_compose' => true]);
        ServiceDatabase::forceCreate(['uuid' => 'store-part-db', 'name' => 'db', 'service_id' => $f->service->id, 'status' => 'running:healthy', 'image' => 'postgres:16', 'is_public' => true, 'public_port' => 5433, 'custom_type' => 'postgresql', 'last_online_at' => '2026-01-02 03:04:05']);
        $f->broken = Service::factory()->create($f->location + ['uuid' => 'store-broken', 'name' => 'broken', 'server_id' => $f->swarm->id]);
        ServiceApplication::forceCreate(['uuid' => 'broken-one', 'name' => 'one', 'service_id' => $f->broken->id, 'status' => 'running:healthy']);
        ServiceApplication::forceCreate(['uuid' => 'broken-two', 'name' => 'two', 'service_id' => $f->broken->id, 'status' => 'restarting', 'exclude_from_status' => true]);
        ServiceDatabase::forceCreate(['uuid' => 'broken-db', 'name' => 'db', 'service_id' => $f->broken->id, 'status' => 'exited']);

        $f->database->update(['status' => 'running:healthy', 'postgres_conf' => 'max_connections = 10', 'custom_docker_run_options' => '--cap-add=NET_ADMIN', 'description' => 'Main']);
        foreach (['redis' => 'exited', 'mysql' => 'running (unhealthy)', 'clickhouse' => 'exited:unhealthy', 'sqlite' => 'restarting'] as $engine => $status) {
            Fixtures::database($f, $engine, ['uuid' => "store-$engine", 'name' => $engine === 'redis' ? 'db 10' : "Db $engine", 'status' => $status]);
        }
        Fixtures::database($f, 'mariadb', ['uuid' => 'store-mariadb', 'name' => 'db 9', 'status' => 'running:healthy']);

        foreach ([$f->application, $f->service, $f->database] as $resource) {
            $resource->tags()->attach($f->tag->id);
            EnvironmentVariable::create(['key' => 'PLAIN', 'value' => 'plain-value', 'comment' => 'What it is', 'resourceable_type' => $resource->getMorphClass(), 'resourceable_id' => $resource->id]);
            EnvironmentVariable::create(['key' => 'LOCKED', 'value' => 'locked-value', 'is_shown_once' => true, 'is_literal' => true, 'is_buildtime' => false, 'resourceable_type' => $resource->getMorphClass(), 'resourceable_id' => $resource->id]);
            LocalPersistentVolume::create(['name' => 'data', 'mount_path' => '/data', 'host_path' => '/srv/data', 'resource_type' => $resource->getMorphClass(), 'resource_id' => $resource->id]);
            LocalFileVolume::withoutEvents(fn () => LocalFileVolume::forceCreate(['uuid' => 'file-'.$resource->uuid, 'fs_path' => '/data/x', 'mount_path' => '/etc/x', 'content' => 'secret', 'is_directory' => false, 'resource_type' => $resource->getMorphClass(), 'resource_id' => $resource->id]));
        }
        foreach ([ServiceApplication::class => 'store-part', ServiceDatabase::class => 'store-part-db'] as $class => $uuid) {
            LocalPersistentVolume::create(['name' => "$uuid-data", 'mount_path' => '/data', 'resource_type' => $class, 'resource_id' => $class::where('uuid', $uuid)->value('id')]);
        }
        SharedEnvironmentVariable::create(['key' => 'B_SHARED', 'value' => 'x', 'type' => 'project', 'project_id' => $f->project->id, 'team_id' => $f->team->id, 'comment' => 'c']);
        SharedEnvironmentVariable::create(['key' => 'A_SHARED', 'value' => 'x', 'type' => 'project', 'project_id' => $f->project->id, 'team_id' => $f->team->id, 'is_multiline' => true]);
        SharedEnvironmentVariable::create(['key' => 'ENV_SHARED', 'value' => 'x', 'type' => 'environment', 'environment_id' => $f->environment->id, 'team_id' => $f->team->id]);

        foreach (['one' => '2026-01-01', 'two' => '2026-01-02'] as $name => $created) {
            ScheduledTask::withoutEvents(fn () => ScheduledTask::forceCreate(['uuid' => "task-$name", 'name' => $name, 'command' => 'echo '.$name, 'frequency' => '* * * * *', 'container' => 'web', 'enabled' => $name === 'one', 'team_id' => $f->team->id, 'application_id' => $f->application->id, 'created_at' => $created]));
        }
        $task = ScheduledTask::where('uuid', 'task-one')->sole();
        foreach (['failed' => 'PASSWORD=hunter22 https://user:pass@example.com', 'success' => null] as $status => $message) {
            $task->executions()->forceCreate(['uuid' => "execution-$status", 'status' => $status, 'message' => $message, 'created_at' => '2026-01-0'.($message ? 1 : 2)]);
        }
        ScheduledTask::withoutEvents(fn () => ScheduledTask::forceCreate(['uuid' => 'task-service', 'name' => 'service', 'command' => 'ls', 'frequency' => 'daily', 'team_id' => $f->team->id, 'service_id' => $f->service->id]));

        foreach (['Zeta', 'alpha'] as $name) {
            $f->$name = S3Storage::withoutEvents(fn () => S3Storage::forceCreate(['uuid' => "s3-$name", 'name' => $name, 'key' => 'k', 'secret' => 's', 'bucket' => 'b', 'region' => 'r', 'endpoint' => 'https://s3.example.com', 'team_id' => $f->team->id]));
        }
        foreach (['one' => $f->Zeta->id, 'two' => null] as $name => $s3) {
            $backup = ScheduledDatabaseBackup::withoutEvents(fn () => ScheduledDatabaseBackup::forceCreate(['uuid' => "backup-$name", 'team_id' => $f->team->id, 'frequency' => 'daily', 'enabled' => true, 'save_s3' => $s3 !== null, 's3_storage_id' => $s3,
                'database_type' => $f->database->getMorphClass(), 'database_id' => $f->database->id, 'created_at' => $s3 ? '2026-01-01' : '2026-01-02']));
            if ($s3) {
                $backup->s3Storages()->attach([$f->alpha->id, $f->Zeta->id]);
            }
        }
        foreach (['failed' => 'Backup failed: PASSWORD=hunter22', 'success' => null] as $status => $message) {
            ScheduledDatabaseBackup::where('uuid', 'backup-one')->sole()->executions()->forceCreate(['uuid' => "backup-execution-$status", 'status' => $status, 'message' => $message, 'size' => 12345678901, 'filename' => '/data/coolify/backups/x.dmp', 'created_at' => '2026-01-0'.($message ? 1 : 2)]);
        }
        $volume = $f->application->persistentStorages()->sole();
        $volume->forceFill(['uuid' => 'store-volume'])->saveQuietly();
        $schedule = ScheduledVolumeBackup::withoutEvents(fn () => ScheduledVolumeBackup::forceCreate(['uuid' => 'volume-backup', 'team_id' => $f->team->id, 'frequency' => 'daily', 'enabled' => true, 'backupable_type' => LocalPersistentVolume::class, 'backupable_id' => $volume->id, 'timeout' => 3600]));
        $schedule->executions()->forceCreate(['uuid' => 'volume-execution', 'status' => 'failed', 'message' => 'PASSWORD=hunter22', 'filename' => '/x.tar', 'created_at' => '2026-01-01']);
        foreach ([3, 12] as $number) {
            ApplicationPreview::withoutEvents(fn () => ApplicationPreview::forceCreate(['uuid' => "preview-$number", 'application_id' => $f->application->id, 'pull_request_id' => $number, 'pull_request_html_url' => "https://github.com/x/y/pull/$number", 'fqdn' => "https://$number.example.com", 'status' => 'exited', 'last_online_at' => '2026-01-02 03:04:05']));
        }
        GithubApp::forceCreate(['uuid' => 'store-github', 'name' => 'Store', 'organization' => 'coollabs', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'team_id' => $f->team->id]);
        GithubApp::forceCreate(['uuid' => 'system-github', 'name' => 'All teams', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'team_id' => 0, 'is_system_wide' => true]);
        GithubApp::forceCreate(['uuid' => 'other-github', 'name' => 'Other', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'team_id' => $f->other->team->id]);

        $log = fn (string $output, string $type = 'stdout', bool $hidden = false): array => ['command' => null, 'output' => $output, 'type' => $type, 'timestamp' => 'x', 'hidden' => $hidden, 'batch' => 1, 'order' => 1];
        $logs = [
            'finished' => json_encode([$log('first'), $log('hidden', hidden: true), $log(' '), $log('failed TOKEN=abcdefgh12345678', 'stderr'), $log("two\nlines")]),
            'failed' => "broken log\r\nhttps://user:pass@example.com\nend", 'queued' => null, 'in_progress' => '"text"', 'cancelled-by-user' => json_encode([$log(str_repeat('é long line ', 900)), $log('end')]),
        ];
        foreach ($logs as $status => $text) {
            ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::create(['application_id' => $f->application->id, 'application_name' => 'store application', 'server_id' => $f->server->id, 'server_name' => 'store server',
                'deployment_uuid' => "deployment-$status", 'commit' => 'HEAD', 'commit_message' => 'Fix "it" / é', 'status' => $status, 'logs' => $text, 'finished_at' => $status === 'finished' ? '2026-01-02 03:04:05' : null]));
        }
        ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::create(['application_id' => $f->other->application->id, 'deployment_uuid' => 'deployment-other', 'status' => 'queued', 'server_id' => $f->other->server->id]));
        Mcp::orderRows();
    },
    'run' => function (object $f, Calls $call): void {
        $mcp = new Mcp($call);
        $uuids = ['get_application' => 'store-application', 'get_database' => 'store-database', 'get_service' => 'store-service', 'get_server' => 'store-server', 'get_project' => 'store-project', 'get_destination' => 'store-destination',
            'get_server_resources' => 'store-server', 'get_server_domains' => 'store-server', 'list_service_applications' => 'store-service', 'list_service_databases' => 'store-service',
            'list_database_backups' => 'store-database', 'list_application_previews' => 'store-application', 'get_deployment' => 'deployment-finished'];
        $resources = ['list_env_keys', 'list_resource_tags', 'list_storages', 'list_scheduled_tasks'];
        $lists = ['get_current_team', 'list_tags', 'list_team_members', 'list_github_apps', 'list_servers', 'list_destinations', 'list_projects', 'list_applications', 'list_services', 'list_databases', 'list_resources',
            'list_unhealthy_resources', 'get_infrastructure_overview', 'list_deployments'];

        // What each kind of token sees.
        foreach (['root', 'reader', 'read', 'memberReader', 'scoped', 'scopedResource', 'server', 'granted', 'foreign', 'scopedElsewhere'] as $role) {
            $tools = array_column($mcp->rpc('tools/list', ['per_page' => 100], role: $role)['result']['tools'], 'name');
            $sees = fn (string $uuid): bool => match ($role) {
                'foreign', 'scopedElsewhere' => false,
                'scopedResource' => in_array($uuid, ['store-application', 'deployment-finished', 'store-project'], true),
                'scoped', 'granted' => ! in_array($uuid, ['store-server'], true),
                default => true,
            };
            foreach (array_intersect($lists, $tools) as $tool) {
                $mcp->ok($tool, [], $role);
            }
            foreach (array_intersect(array_keys($uuids), $tools) as $tool) {
                if ($uuids[$tool] === 'store-destination' || $tool === 'get_destination') {
                    $role === 'foreign' ? $mcp->error($tool, ['uuid' => $uuids[$tool]], 'not found', $role) : $mcp->ok($tool, ['uuid' => $uuids[$tool]], $role);

                    continue;
                }
                $sees($uuids[$tool]) ? $mcp->ok($tool, ['uuid' => $uuids[$tool]], $role) : $mcp->error($tool, ['uuid' => $uuids[$tool]], 'not found', $role);
            }
            foreach (array_intersect($resources, $tools) as $tool) {
                $sees('store-application') ? $mcp->ok($tool, ['resource' => 'application', 'uuid' => 'store-application'], $role) : $mcp->error($tool, ['resource' => 'application', 'uuid' => 'store-application'], 'not found', $role);
            }
            $mcp->ok('search_resources', ['query' => 'store'], $role);
            $mcp->rpc('resources/read', ['uri' => 'coolify://overview'], role: $role);
            $sees('store-application') ? $mcp->rpc('resources/read', ['uri' => 'coolify://application/store-application'], role: $role) : $mcp->rpc('resources/read', ['uri' => 'coolify://application/store-application'], 500, $role);
        }

        // Every read tool refuses a token without the ability, and calls without or with a wrong argument.
        foreach ([...$lists, ...array_keys($uuids), ...$resources, 'search_resources', 'get_environment', 'get_service_application', 'get_service_database', 'list_shared_env_keys', 'list_scheduled_task_executions', 'list_service_templates'] as $tool) {
            $mcp->error($tool, [], 'Missing required permissions: read', 'deploy');
        }
        foreach (array_keys($uuids) as $tool) {
            $mcp->error($tool, [], 'uuid argument is required.');
            $mcp->error($tool, ['uuid' => 5], 'uuid argument is required.');
            $mcp->error($tool, ['uuid' => 'missing'], 'not found');
        }
        foreach ($resources as $tool) {
            foreach ([[], ['resource' => 'server'], ['resource' => ['application']]] as $arguments) {
                $mcp->error($tool, $arguments + ['uuid' => 'x'], 'resource must be one of');
            }
            $mcp->error($tool, ['resource' => 'service'], 'uuid argument is required.');
            $mcp->error($tool, ['resource' => 'service', 'uuid' => 'store-application'], 'not found');
            $mcp->ok($tool, ['resource' => 'service', 'uuid' => 'store-service']);
            if ($tool !== 'list_scheduled_tasks') {
                $mcp->ok($tool, ['resource' => 'database', 'uuid' => 'store-database']);
            }
        }

        // Details of the other kinds
        foreach (['store-compose', 'store-replicated'] as $uuid) {
            $mcp->ok('get_application', ['uuid' => $uuid]);
            $mcp->ok('get_application', ['uuid' => $uuid], 'read');
        }
        foreach (['redis', 'mysql', 'clickhouse', 'sqlite', 'mariadb'] as $engine) {
            $mcp->ok('get_database', ['uuid' => "store-$engine"]);
            $mcp->ok('get_database', ['uuid' => "store-$engine"], 'read');
        }
        $mcp->ok('get_service', ['uuid' => 'store-broken']);
        foreach (['store-builder', 'store-swarm'] as $uuid) {
            $mcp->ok('get_server', ['uuid' => $uuid], 'read');
            $mcp->ok('get_server_resources', ['uuid' => $uuid]);
            $mcp->ok('get_server_domains', ['uuid' => $uuid]);
        }
        $mcp->ok('get_destination', ['uuid' => 'store-swarm-network']);
        foreach (['failed', 'queued', 'in_progress', 'cancelled-by-user', 'finished'] as $status) {
            $mcp->ok('get_deployment', ['uuid' => "deployment-$status", 'include_log_summary' => true]);
        }
        $mcp->ok('get_deployment', ['uuid' => 'deployment-finished', 'include_log_summary' => 'yes', 'log_lines' => 1], 'reader');
        $mcp->ok('get_deployment', ['uuid' => 'deployment-failed', 'include_log_summary' => 1, 'log_lines' => '2']);
        $mcp->error('get_deployment', ['uuid' => 'deployment-finished', 'include_log_summary' => true], 'read:sensitive', 'read');
        $mcp->error('get_deployment', ['uuid' => 'deployment-other'], 'not found');

        // Parts of a service
        foreach (['application' => 'store-part', 'database' => 'store-part-db'] as $kind => $uuid) {
            $tool = "get_service_$kind";
            $mcp->ok($tool, ['service_uuid' => 'store-service', 'uuid' => $uuid]);
            $mcp->ok($tool, ['service_uuid' => 'store-service', 'uuid' => $uuid], 'granted');
            $mcp->error($tool, ['uuid' => $uuid], 'service_uuid argument is required.');
            $mcp->error($tool, ['service_uuid' => 'store-service'], 'uuid argument is required.');
            $mcp->error($tool, ['service_uuid' => 'store-broken', 'uuid' => $uuid], 'not found');
            foreach (['foreign', 'scopedResource'] as $role) {
                $mcp->error($tool, ['service_uuid' => 'store-service', 'uuid' => $uuid], 'not found', $role);
            }
        }

        // Environments, shared variables and task executions
        foreach (['store-environment', 'production'] as $key) {
            $mcp->ok('get_environment', ['project_uuid' => 'store-project', 'environment_name_or_uuid' => $key]);
        }
        $mcp->ok('get_environment', ['project_uuid' => 'store-project', 'environment_name_or_uuid' => 'production', 'sample_per_type' => 1], 'scoped');
        $mcp->ok('get_environment', ['project_uuid' => 'store-project', 'environment_name_or_uuid' => 'production', 'sample_per_type' => 3], 'scopedResource');
        $mcp->error('get_environment', [], 'project_uuid argument is required.');
        $mcp->error('get_environment', ['project_uuid' => 'store-project'], 'environment_name_or_uuid argument is required.');
        $mcp->error('get_environment', ['project_uuid' => 'other-project', 'environment_name_or_uuid' => 'production'], 'Project [other-project] not found.');
        $mcp->error('get_environment', ['project_uuid' => 'store-project', 'environment_name_or_uuid' => 'staging'], 'Environment [staging] not found.');
        foreach (['root', 'read', 'scoped', 'granted'] as $role) {
            $mcp->ok('list_shared_env_keys', ['scope' => 'project', 'uuid' => 'store-project'], $role);
            $mcp->ok('list_shared_env_keys', ['scope' => 'environment', 'uuid' => 'store-environment'], $role);
        }
        $mcp->ok('list_shared_env_keys', ['scope' => 'environment', 'uuid' => 'production', 'project_uuid' => 'store-project']);
        foreach (['foreign', 'scopedResource'] as $role) {
            $mcp->error('list_shared_env_keys', ['scope' => 'project', 'uuid' => 'store-project'], 'not found', $role);
            $mcp->error('list_shared_env_keys', ['scope' => 'environment', 'uuid' => 'store-environment'], 'not found', $role);
        }
        $mcp->error('list_shared_env_keys', ['scope' => 'team', 'uuid' => 'x'], 'scope must be');
        $mcp->error('list_shared_env_keys', ['scope' => 'project'], 'uuid argument is required.');
        $mcp->error('list_shared_env_keys', ['scope' => 'environment', 'uuid' => 'production'], 'not found');
        $task = ['resource' => 'application', 'uuid' => 'store-application', 'task_uuid' => 'task-one'];
        foreach (['root', 'read', 'reader', 'scopedResource'] as $role) {
            $mcp->ok('list_scheduled_task_executions', $task, $role);
        }
        $mcp->ok('list_scheduled_task_executions', ['per_page' => 1] + $task);
        $mcp->error('list_scheduled_task_executions', $task, 'not found', 'foreign');
        $mcp->error('list_scheduled_task_executions', ['resource' => 'database'] + $task, 'resource must be one of');
        $mcp->error('list_scheduled_task_executions', ['uuid' => ''] + $task, 'uuid argument is required.');
        $mcp->error('list_scheduled_task_executions', ['task_uuid' => null] + $task, 'task_uuid argument is required.');
        $mcp->error('list_scheduled_task_executions', ['task_uuid' => 'task-service'] + $task, 'Scheduled task [task-service] not found.');

        // Backup executions of a database and of a volume
        $backup = ['database_uuid' => 'store-database', 'scheduled_backup_uuid' => 'backup-one'];
        $volume = ['resource' => 'application', 'uuid' => 'store-application', 'storage_uuid' => 'store-volume'];
        foreach (['root', 'read', 'reader', 'granted'] as $role) {
            $mcp->ok('list_backup_executions', $backup, $role);
            $mcp->ok('list_backup_executions', $volume, $role);
        }
        $mcp->ok('list_backup_executions', $backup + ['per_page' => 1, 'page' => 2]);
        $mcp->ok('list_backup_executions', $backup + ['per_page' => 1]);
        $mcp->ok('list_backup_executions', $volume + ['per_page' => 1, 'page' => 2]);
        $mcp->error('list_backup_executions', $backup, 'Missing required permissions: read', 'deploy');
        $mcp->error('list_backup_executions', [], 'database_uuid argument is required.');
        $mcp->error('list_backup_executions', ['database_uuid' => 'store-database'], 'scheduled_backup_uuid argument is required.');
        $mcp->error('list_backup_executions', ['database_uuid' => 'other-database'] + $backup, 'Database [other-database] not found.');
        $mcp->error('list_backup_executions', ['database_uuid' => 'store-redis'] + $backup, 'Backup schedule [backup-one] not found.');
        $mcp->error('list_backup_executions', ['resource' => 'server'] + $volume, 'resource must be one of');
        $mcp->error('list_backup_executions', ['storage_uuid' => 'x'], 'resource must be one of');
        $mcp->error('list_backup_executions', ['storage_uuid' => 'a b'] + $volume, 'storage_uuid is missing or has invalid characters.');
        $mcp->error('list_backup_executions', ['uuid' => ['x']] + $volume, 'uuid is missing or has invalid characters.');
        $mcp->error('list_backup_executions', ['storage_uuid' => 'missing'] + $volume, 'not found');
        foreach (['foreign', 'scopedElsewhere'] as $role) {
            $mcp->error('list_backup_executions', $backup, 'not found', $role);
            $mcp->error('list_backup_executions', $volume, 'not found', $role);
        }

        // Filters
        $filters = [['project_uuid' => 'store-project'], ['project_uuid' => 'store-elsewhere'], ['project_uuid' => 'other-project'], ['environment_uuid' => 'store-environment'], ['environment_uuid' => 'other-environment'], ['server_uuid' => 'store-server'],
            ['server_uuid' => 'store-swarm'], ['server_uuid' => 'other-server'], ['status' => 'RUNNING'], ['status' => 'unhealthy'], ['status' => 'exited'], ['status' => ' running '], ['status' => '%'], ['name' => 'STORE'], ['name' => '10%'], ['name' => '_10'],
            ['name' => 'store', 'status' => 'running', 'per_page' => 1]];
        foreach (['list_applications', 'list_services', 'list_databases'] as $tool) {
            foreach ($filters as $arguments) {
                $mcp->ok($tool, $arguments);
            }
            foreach (['project_uuid', 'environment_uuid', 'server_uuid', 'status', 'name'] as $argument) {
                $mcp->error($tool, [$argument => ''], 'must be a non-empty string.');
                $mcp->error($tool, [$argument => 7], 'must be a non-empty string.');
            }
            $mcp->error($tool, ['name' => '  '], 'name argument must be a non-empty string.');
        }
        foreach (['list_applications', 'list_resources'] as $tool) {
            foreach (['store-tag', 'STORE-TAG', 'other-tag'] as $tag) {
                $mcp->ok($tool, ['tag' => $tag, 'project_uuid' => 'store-project']);
            }
            $mcp->error($tool, ['tag' => ' '], 'tag argument must be a non-empty string.');
        }
        foreach (['application', 'service', 'database'] as $type) {
            $mcp->ok('list_resources', ['type' => $type, 'per_page' => 2]);
        }
        $mcp->error('list_resources', ['type' => 'server'], 'type must be one of');
        $mcp->error('list_resources', ['project_uuid' => ''], 'project_uuid must be a non-empty string.');
        foreach (['root', 'read', 'server'] as $role) {
            foreach ([true, false, 'TRUE', '0'] as $reachable) {
                $mcp->ok('list_servers', ['reachable' => $reachable, 'per_page' => 1], $role);
            }
        }
        $mcp->error('list_servers', ['reachable' => 'maybe'], 'reachable must be true or false.');
        $mcp->error('list_servers', ['reachable' => 1], 'reachable must be true or false.');
        $mcp->ok('list_destinations', ['server_uuid' => 'store-swarm']);
        $mcp->ok('list_destinations', ['server_uuid' => 'store-server', 'per_page' => 1], 'server');
        $mcp->error('list_destinations', ['server_uuid' => 'store-swarm'], 'not found', 'server');
        $mcp->error('list_destinations', ['server_uuid' => 'other-server'], 'not found');
        $mcp->error('list_destinations', ['server_uuid' => ''], 'server_uuid must be a non-empty string.');
        foreach ([['status' => 'all'], ['status' => 'finished'], ['status' => ''], ['status' => 4], ['status' => 'all', 'per_page' => 2, 'page' => 2]] as $arguments) {
            $mcp->ok('list_deployments', $arguments);
        }
        $mcp->ok('list_deployments', ['application_uuid' => 'store-compose']);
        $mcp->error('list_deployments', ['application_uuid' => ''], 'application_uuid must be a non-empty string.');
        $mcp->error('list_deployments', ['application_uuid' => 'other-application'], 'not found');

        // Pages
        foreach ([['page' => 2, 'per_page' => 3], ['page' => '2', 'per_page' => '3'], ['page' => 0, 'per_page' => 0], ['page' => 90, 'per_page' => 1000], ['page' => PHP_INT_MAX], ['page' => 'x', 'per_page' => 2.9], ['page' => true, 'per_page' => [1]]] as $arguments) {
            $mcp->ok('list_resources', $arguments);
            $mcp->ok('list_unhealthy_resources', $arguments);
            $mcp->ok('list_application_previews', $arguments + ['uuid' => 'store-application']);
        }
        foreach ([[], ['sample_per_type' => 1], ['sample_per_type' => 2], ['sample_per_type' => 50]] as $arguments) {
            $mcp->ok('list_unhealthy_resources', ['sample_only' => true] + $arguments);
        }
        for ($page = 1; $page <= 6; $page++) {
            $mcp->ok('list_unhealthy_resources', ['per_page' => 2, 'page' => $page]);
        }
        foreach ([[], ['search' => ' POSTGRES '], ['search' => 'no such thing'], ['search' => ['x'], 'per_page' => 3, 'page' => 4]] as $arguments) {
            $mcp->ok('list_service_templates', $arguments + ['per_page' => 20]);
        }

        // Search
        foreach ([['query' => 'STORE application'], ['query' => ' db '], ['query' => '10.0.0'], ['query' => 'examples'], ['query' => '100%'], ['query' => 'store-swarm'], ['query' => 'store', 'limit' => 3], ['query' => 'db', 'limit' => 0], ['query' => 'store', 'types' => 'database, server'],
            ['query' => 'store', 'types' => ['project', 'nothing']], ['query' => 'nothing at all']] as $arguments) {
            $mcp->ok('search_resources', $arguments);
        }
        foreach ([['query' => ''], ['query' => ' '], ['query' => 5]] as $arguments) {
            $mcp->error('search_resources', $arguments, 'query argument is required.');
        }
        $mcp->error('search_resources', ['query' => 'x', 'types' => 'team'], 'types must include');
        $mcp->error('search_resources', ['query' => 'x', 'types' => 5], 'types must be a comma-separated string');
        $mcp->rpc('resources/read', ['uri' => 'coolify://overview'], 500, 'deploy');

        // In the trash: only the deployment stays readable.
        $f->application->deleteQuietly();
        $mcp->ok('get_deployment', ['uuid' => 'deployment-finished']);
        $mcp->error('get_application', ['uuid' => 'store-application'], 'not found');
        $mcp->error('list_deployments', ['application_uuid' => 'store-application'], 'not found');
    },
];
