<?php

use App\Models\ApplicationPreview;
use App\Models\CloudProviderToken;
use App\Models\DnsProviderZone;
use App\Models\DockerCleanupExecution;
use App\Models\EnvironmentVariable;
use App\Models\GithubApp;
use App\Models\IntegrationToken;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\ScheduledVolumeBackup;
use App\Models\SharedEnvironmentVariable;
use App\Support\ResourceStartActivity;
use phpseclib3\Crypt\EC;
use Spatie\Activitylog\Models\Activity;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Mcp;

/*
 * The actions of the MCP tools for API routes that no other case file calls. McpReplay sends the requests of the other files
 * through their tools.
 */
return [
    'fixtures' => function (object $f): void {
        Mcp::fixtures($f);
        foreach ([$f, $f->other] as $side) {
            [$name, $team] = [$side->name, ['team_id' => $side->team->id]];
            $volume = (new LocalPersistentVolume)->forceFill(['uuid' => "$name-volume", 'name' => "$name-data", 'mount_path' => '/data', 'resource_id' => $side->application->id, 'resource_type' => $side->application->getMorphClass()]);
            $volume->saveQuietly();
            ScheduledVolumeBackup::forceCreate($team + ['uuid' => "$name-volume-backup", 'backupable_type' => LocalPersistentVolume::class, 'backupable_id' => $volume->id, 'frequency' => 'daily']);
            ApplicationPreview::withoutEvents(fn () => ApplicationPreview::forceCreate(['uuid' => "$name-preview", 'application_id' => $side->application->id, 'pull_request_id' => 3, 'pull_request_html_url' => 'https://github.com/x/y/pull/3', 'fqdn' => "https://3.$name.example.com"]));
            PrivateKey::withoutEvents(fn () => PrivateKey::forceCreate($team + ['uuid' => "$name-key", 'name' => "$name key", 'private_key' => $key = EC::createKey('Ed25519')->toString('OpenSSH'), 'fingerprint' => PrivateKey::generateFingerprint($key)]));
            S3Storage::forceCreate($team + ['uuid' => "$name-s3", 'name' => $name, 'region' => 'eu', 'key' => 'login', 'secret' => 'store-secret', 'bucket' => 'bucket', 'endpoint' => 'http://s3.example.com', 'is_usable' => true]);
            GithubApp::forceCreate($team + ['uuid' => "$name-github", 'name' => $name, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'client_secret' => 'client-secret', 'webhook_secret' => 'hook-secret', 'is_public' => false]);
            $dns = IntegrationToken::forceCreate($team + ['uuid' => "$name-cloudflare", 'provider' => 'cloudflare', 'name' => $name, 'token' => 'stored-secret', 'capabilities' => ['dns'], 'metadata' => ['zones_synced_at' => '2026-01-01T00:00:00+00:00']]);
            DnsProviderZone::forceCreate(['uuid' => "$name-zone", 'integration_token_id' => $dns->id, 'provider_zone_id' => 'zone', 'name' => "$name.example"]);
            CloudProviderToken::forceCreate($team + ['uuid' => "$name-cloud", 'provider' => 'hetzner', 'token' => "$name-secret", 'name' => $name]);
            DockerCleanupExecution::forceCreate(['uuid' => "$name-cleanup", 'server_id' => $side->server->id, 'status' => 'success', 'message' => 'Freed 1 GB']);
            foreach ([$side->application, $side->database, $side->service] as $resource) {
                EnvironmentVariable::create(['key' => 'LOCKED', 'value' => 'locked-value', 'is_shown_once' => true, 'resourceable_type' => $resource->getMorphClass(), 'resourceable_id' => $resource->id]);
                EnvironmentVariable::create(['key' => 'PLAIN', 'value' => 'plain-value', 'resourceable_type' => $resource->getMorphClass(), 'resourceable_id' => $resource->id]);
            }
            foreach (['team' => [], 'project' => ['project_id' => $side->project->id], 'environment' => ['environment_id' => $side->environment->id], 'server' => ['server_id' => $side->server->id]] as $type => $owner) {
                SharedEnvironmentVariable::create($team + $owner + ['key' => strtoupper($type), 'value' => "$type-value", 'type' => $type]);
            }
        }
        $f->team->emailNotificationSettings->update(['smtp_host' => 'mail.example.com', 'smtp_password' => 'mail-secret', 'smtp_enabled' => true]);
        $f->team->discordNotificationSettings->update(['discord_webhook_url' => 'https://discord.com/api/webhooks/secret']);
        $f->activity = Activity::forceCreate(['log_name' => 'default', 'description' => '[]', 'properties' => ['type_uuid' => $f->database->uuid, 'operation' => ResourceStartActivity::DATABASE_IMPORT_OPERATION, 'status' => 'finished', 'team_id' => $f->team->id]])->id;
        Mcp::orderRows();
    },
    'run' => function (object $f, Calls $call): void {
        $mcp = new Mcp($call);

        // One record: the own team, a token without the ability, and a record of another team.
        foreach ([
            ['get_application_preview', 'get', 'store-application', 'other-application', ['pull_request_id' => '3']],
            ['manage_storage', 'get_backup', 'store-application', 'other-application', ['resource' => 'application', 'storage_uuid' => 'store-volume']],
            ['manage_dns', 'status', 'store-application', 'other-application', ['resource' => 'application']],
            ['manage_dns', 'status', 'store-service', 'other-service', ['resource' => 'service']],
            ['manage_secret_manager', 'get', 'store-application', 'other-application', ['resource' => 'application']],
            ['manage_secret_manager', 'get', 'store-service', 'other-service', ['resource' => 'service']],
            ['manage_secret_manager', 'get', 'store-database', 'other-database', ['resource' => 'database']],
            ['manage_server', 'get_sentinel', 'store-server', 'other-server', []],
            ['manage_proxy', 'get', 'store-server', 'other-server', []],
            ['manage_cloudflare_tunnel', 'get', 'store-server', 'other-server', []],
            ['docker_cleanup', 'get', 'store-server', 'other-server', []],
            ['docker_cleanup', 'executions', 'store-server', 'other-server', []],
            ['manage_private_key', 'get', 'store-key', 'other-key', []],
            ['manage_s3_storage', 'get', 'store-s3', 'other-s3', []],
            ['manage_integration_tokens', 'get', 'store-cloudflare', 'other-cloudflare', []],
            ['cloud_provider', 'get_token', 'store-cloud', 'other-cloud', []],
            ['get_vulnerabilities', 'resource', 'store-application', 'other-application', ['resource' => 'application']],
            ['get_vulnerabilities', 'resource', 'store-service', 'other-service', ['resource' => 'service']],
            ['get_vulnerabilities', 'resource', 'store-database', 'other-database', ['resource' => 'database']],
            ['manage_image_scanning', 'get_server', 'store-server', 'other-server', []],
        ] as [$tool, $action, $own, $foreign, $more]) {
            $arguments = ['action' => $action] + $more;
            foreach (['root', 'read', 'reader'] as $role) {
                $mcp->ok($tool, ['uuid' => $own] + $arguments, $role);
            }
            $mcp->error($tool, ['uuid' => $foreign] + $arguments, 'not found');
            $mcp->error($tool, ['uuid' => 'missing'] + $arguments, 'not found');
            $mcp->error($tool, $arguments, 'uuid is missing or has invalid characters.');
            $mcp->error($tool, ['uuid' => '../teams'] + $arguments, 'uuid is missing or has invalid characters.');
        }

        // Lists
        foreach ([
            ['manage_private_key', 'list', []], ['manage_s3_storage', 'list', []], ['manage_git_source', 'list', ['resource' => 'github']], ['manage_git_source', 'list', ['resource' => 'gitlab']], ['manage_git_source', 'list', ['resource' => 'gitea']],
            ['manage_integration_tokens', 'list', []], ['manage_integration_tokens', 'zones', []], ['cloud_provider', 'list_tokens', []], ['list_audit_events', 'list', []], ['list_audit_events', 'list', ['data' => ['per_page' => 2, 'page' => 2]]],
            ['get_vulnerabilities', 'list', []],
            ...array_map(fn (string $channel): array => ['manage_notifications', 'get', ['resource' => $channel]], ['email', 'discord', 'slack', 'telegram', 'pushover', 'ntfy', 'gotify', 'webhook']),
        ] as [$tool, $action, $more]) {
            foreach (['root', 'read', 'reader', 'foreign'] as $role) {
                $mcp->ok($tool, ['action' => $action] + $more, $role);
            }
        }
        foreach (['manage_private_key' => 'list', 'manage_s3_storage' => 'list', 'manage_integration_tokens' => 'zones', 'cloud_provider' => 'list_tokens'] as $tool => $action) {
            $mcp->error($tool, ['action' => $action], 'Missing required permissions: read', 'write');
        }
        $mcp->error('manage_git_source', ['action' => 'list', 'resource' => 'svn'], 'resource must be one of');
        $mcp->error('manage_notifications', ['action' => 'get'], 'resource must be one of');

        // Values of environment variables
        foreach ([
            'application' => 'store-application', 'database' => 'store-database', 'service' => 'store-service', 'team' => null, 'project' => 'store-project', 'environment' => 'store-project', 'server' => 'store-server',
        ] as $resource => $uuid) {
            $arguments = ['action' => 'list', 'resource' => $resource, 'environment_name_or_uuid' => 'store-environment'];
            foreach (['root', 'reader'] as $role) {
                $mcp->ok('get_env_values', array_filter(['uuid' => $uuid]) + $arguments, $role);
            }
            if ($uuid !== null) {
                $mcp->error('get_env_values', ['uuid' => str_replace('store', 'other', $uuid)] + $arguments, 'not found');
            }
        }

        // The state of an import
        $mcp->ok('get_database_import', ['action' => 'get', 'resource' => 'database', 'uuid' => 'store-database', 'activity_id' => (string) $f->activity]);
        $mcp->error('get_database_import', ['action' => 'get', 'resource' => 'database', 'uuid' => 'store-database', 'activity_id' => '99999'], 'not found');
        $mcp->error('get_database_import', ['action' => 'get', 'resource' => 'database', 'uuid' => 'other-database', 'activity_id' => (string) $f->activity], 'not found');

        // Projects
        $mcp->ok('manage_project', ['action' => 'create', 'data' => ['name' => 'By MCP', 'description' => 'text']]);
        $mcp->error('manage_project', ['action' => 'create', 'data' => ['name' => 'By MCP', 'x' => 1]], 'x');
        $mcp->error('manage_project', ['action' => 'create', 'data' => 'text'], 'data must be a JSON object.');
        $mcp->error('manage_project', ['action' => 'create', 'data' => ['name' => 'By MCP']], 'not authorized', 'granted');
        $project = ['uuid' => 'store-project'];
        foreach (['update' => ['name' => 'Renamed'], 'create_environment' => ['name' => 'staging']] as $action => $data) {
            $mcp->ok('manage_project', $project + ['action' => $action, 'data' => $data]);
            $mcp->error('manage_project', $project + ['action' => $action, 'data' => ['name' => ['x']]], 'Validation failed.');
            $mcp->error('manage_project', ['uuid' => 'other-project', 'action' => $action, 'data' => $data], 'not found');
        }
        // The middleware that makes an empty text null does not run for a tool, so PHP keeps the empty name.
        $mcp->ok('manage_project', $project + ['action' => 'update', 'data' => ['name' => '']]);
        $staging = ['environment_name_or_uuid' => 'staging'] + $project;
        $mcp->ok('manage_project', $staging + ['action' => 'update_environment', 'data' => ['description' => 'Tests']]);
        $mcp->error('manage_project', ['environment_name_or_uuid' => 'missing', 'action' => 'update_environment', 'data' => ['description' => 'x']] + $project, 'not found');
        $mcp->error('manage_project', $staging + ['action' => 'delete_environment'], 'requires confirm=true');
        $mcp->ok('manage_project', $staging + ['action' => 'delete_environment', 'confirm' => true]);
        $mcp->error('manage_project', ['environment_name_or_uuid' => 'store-environment', 'action' => 'delete_environment', 'confirm' => true] + $project, '');
        $mcp->error('manage_project', $project + ['action' => 'delete', 'confirm' => true], '');
        $mcp->ok('manage_project', ['uuid' => 'store-elsewhere', 'action' => 'delete', 'confirm' => true]);

        // A service from a Compose file
        $place = ['project_uuid' => 'store-project', 'environment_uuid' => 'store-environment', 'server_uuid' => 'store-server'];
        $call->random(['name'], false);
        $mcp->ok('create_service', ['action' => 'compose', 'data' => ['name' => 'Stack', 'docker_compose_raw' => base64_encode("services:\n  web:\n    image: nginx:1\n")] + $place]);
        $mcp->error('create_service', ['action' => 'compose', 'data' => ['docker_compose_raw' => 'services: ['] + $place], '');
    },
];
