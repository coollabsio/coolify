<?php

namespace Tests\Support\LaravelGoAccess;

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\DockerCleanupExecution;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentConfigRevision;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\ImageSbom;
use App\Models\ImageScan;
use App\Models\IntegrationToken;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\ProxyConfigurationVersion;
use App\Models\ResourceLink;
use App\Models\S3Storage;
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
use App\Models\SharedEnvironmentVariable;
use App\Models\StandalonePostgresql;
use App\Models\Star;
use App\Models\Tag;
use App\Models\Team;
use App\Models\TeamInvitation;
use App\Models\TrustedPublisher;
use App\Models\User;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use phpseclib3\Crypt\EC;

/**
 * One record of each kind that a route can name. The uuids and names start with the side, and each secret value starts with "hush-<side>".
 */
final class Records
{
    /** @var array<string, Model> */
    public array $of = [];

    /** Text that only the records of this side have. */
    public function __construct(public readonly string $side, public readonly Team $team, public readonly User $user)
    {
        $this->infrastructure();
        $this->resources();
        $this->history();
    }

    /** The value of a route parameter, or null when the parameter names no record. */
    public function key(string $uri, string $method, string $parameter): string|int|null
    {
        $kind = $this->kind($uri, $method, $parameter);
        if ($kind === null) {
            return null;
        }
        [$kind, $column] = explode('.', $kind) + [1 => 'uuid'];

        return match ($kind) {
            'link_pair' => 'application:'.$this->of['application']->id.'|postgresql:'.$this->of['database']->id,
            default => $this->of[$kind]->getAttribute($column),
        };
    }

    private function kind(string $uri, string $method, string $parameter): ?string
    {
        $has = fn (string $text): bool => str_contains($uri, $text);
        $variable = $has('server') ? 'server_variable' : ($has('environments/') ? 'environment_variable' : ($has('team/envs') ? 'team_variable' : 'project_variable'));
        $resource = match (true) {
            $has('/service/') || $has('services/') => 'service',
            $has('/database/') || $has('databases/') => 'database',
            default => 'application',
        };

        return match ($parameter) {
            'project_uuid' => 'project',
            'environment_uuid', 'environment_name_or_uuid' => 'environment',
            'application_uuid', 'resource_uuid' => 'application',
            'database_uuid', 'databaseUuid' => $has('services/') ? 'service_database' : 'database',
            'service_uuid' => 'service',
            'server_uuid' => 'server',
            'stack_service_uuid' => $has('backup') || $has('import') ? 'service_database' : 'service_application',
            'app_uuid' => 'service_application',
            'environment_variable' => "{$resource}_env.id",
            'env_uuid' => "{$resource}_env",
            'env_id' => "$variable.id",
            'variable_id' => 'environment_variable.id',
            'task_uuid' => $resource === 'service' ? 'service_task' : 'task',
            'execution_id' => $resource === 'service' ? 'service_task_execution.id' : 'task_execution.id',
            'executionId' => $has('volume') ? 'volume_execution.id' : 'backup_execution.id',
            'execution_uuid' => $has('docker-cleanup') ? 'cleanup' : 'backup_execution',
            'backup_uuid', 'scheduled_backup_uuid' => match (true) {
                $has('stack_service_uuid') => 'part_backup',
                $has('volume') || $has('storage') || $resource === 'application' => $resource === 'application' ? 'volume_backup' : "{$resource}_volume_backup",
                default => 'backup',
            },
            'deployment_uuid' => 'deployment.deployment_uuid',
            'storage_uuid' => str_starts_with($uri, 'storages/') ? 's3' : ($has('file') ? 'file' : match ($resource) {
                'database' => 'database_volume',
                'service' => 'service_volume',
                default => 'volume',
            }),
            'github_app_uuid' => 'github',
            'github_app_id' => 'github.id',
            'gitlab_app_uuid' => 'gitlab',
            'gitlab_app_id' => 'gitlab.id',
            'gitea_app_uuid' => 'gitea',
            'destination_uuid' => 'destination',
            'key_uuid', 'private_key_uuid' => 'key',
            'cloud_token_uuid' => 'cloud_token',
            'cloud_init_script_uuid', 'script_uuid' => 'script',
            'token_uuid' => $has('integration') ? 'integration' : 'cloud_token',
            'token_id' => 'api_token.id',
            'publisher_id' => 'publisher.id',
            'version_uuid' => 'proxy_version',
            'revision_uuid' => 'revision',
            'scan_uuid' => 'scan',
            'link_uuid' => 'link',
            'link_id' => 'link_pair',
            'pull_request_id' => 'preview.pull_request_id',
            'activity', 'activity_id' => ($has('server') ? 'activity' : "{$resource}_activity").'.id',
            'star' => 'star.id',
            'tagName' => 'tag.name',
            'tag_uuid' => 'tag',
            'team_id' => 'team.id',
            'user_id' => 'user.id',
            'id' => match (true) {
                $has('/teams/') => 'team.id',
                $has('cloud-init-scripts') => 'script.id',
                default => null,
            },
            'uuid' => match (true) {
                $has('failed-jobs') => null,
                $has('invitations') => 'invitation',
                $has('config/revisions') => 'revision',
                $has('config/links') => 'config_link',
                $has('cloud-init-scripts') => 'script',
                $has('cloud-tokens') => 'cloud_token',
                $has('integration-tokens') => 'integration',
                $has('security/keys') => 'key',
                $has('s3-storages') => 's3',
                $has('/destinations/{uuid}') => 'destination',
                $has('/tags/{uuid}') => 'tag',
                $has('/deployments/{uuid}') && ! str_starts_with($uri, 'resources/') => 'deployment.deployment_uuid',
                $has('/environments/{uuid}') => 'environment',
                $has('projects/{uuid}') || $has('shared-variables') => 'project',
                $has('services/') => 'service',
                $has('databases/') || $has('/database/') || $has('database-import') => 'database',
                $has('server') && ! $has('resources/') => 'server',
                default => 'application',
            },
            default => null,
        };
    }

    private function infrastructure(): void
    {
        [$side, $team] = [$this->side, ['team_id' => $this->team->id]];
        $this->of['team'] = $this->team;
        $this->of['user'] = $this->user;
        $this->of['key'] = PrivateKey::factory()->create($team + ['name' => "$side key", 'private_key' => EC::createKey('Ed25519')->toString('OpenSSH')]);
        $this->of['server'] = Server::factory()->create($team + ['uuid' => "$side-server", 'name' => "$side server", 'ip' => '10.0.'.$this->team->id.'.'.Server::count() + 1, 'private_key_id' => $this->of['key']->id]);
        $this->of['server']->settings->update(['is_reachable' => true, 'is_usable' => true, 'logdrain_axiom_api_key' => "hush-$side-axiom"]);
        $this->of['destination'] = $this->of['server']->standaloneDockers()->firstOrFail();
        $this->of['destination']->forceFill(['uuid' => "$side-destination"])->save();
        $this->of['tag'] = Tag::create($team + ['name' => "$side-tag"]);
        $this->of['s3'] = S3Storage::forceCreate($team + ['uuid' => "$side-s3", 'name' => "$side s3", 'region' => 'us-east-1', 'key' => "hush-$side-s3-key", 'secret' => "hush-$side-s3-secret", 'bucket' => "$side-bucket", 'endpoint' => 'https://s3.example.com', 'is_usable' => true]);
        $this->of['integration'] = IntegrationToken::forceCreate($team + ['uuid' => "$side-integration", 'name' => "$side doppler", 'provider' => 'doppler', 'token' => "hush-$side-doppler", 'capabilities' => ['secrets']]);
        $this->of['cloud_token'] = CloudProviderToken::forceCreate($team + ['uuid' => "$side-cloud", 'name' => "$side hetzner", 'provider' => 'hetzner', 'token' => "hush-$side-hetzner"]);
        $this->of['script'] = CloudInitScript::forceCreate($team + ['uuid' => "$side-script", 'name' => "$side script", 'script' => "echo hush-$side-script"]);
        $this->of['github'] = GithubApp::forceCreate($team + ['uuid' => "$side-github", 'name' => "$side github", 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'is_public' => false, 'app_id' => 100, 'installation_id' => 200, 'client_id' => 'client', 'client_secret' => "hush-$side-client", 'webhook_secret' => "hush-$side-webhook", 'private_key_id' => $this->of['key']->id]);
        $this->of['gitlab'] = GitlabApp::forceCreate($team + ['uuid' => "$side-gitlab", 'name' => "$side gitlab", 'api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com', 'webhook_token' => "hush-$side-gitlab"]);
        $this->of['gitea'] = GiteaApp::forceCreate($team + ['uuid' => "$side-gitea", 'name' => "$side gitea", 'api_url' => 'https://gitea.example.com/api/v1', 'html_url' => 'https://gitea.example.com', 'webhook_secret' => "hush-$side-gitea"]);
        $this->of['invitation'] = TeamInvitation::forceCreate($team + ['uuid' => "$side-invitation", 'email' => "$side-invited@example.com", 'role' => 'member', 'link' => "http://coolify.test/invitations/$side-invitation", 'via' => 'link']);
        $this->of['publisher'] = TrustedPublisher::forceCreate($team + ['uuid' => "$side-publisher", 'name' => "$side publisher", 'user_id' => $this->user->id, 'issuer' => 'https://token.actions.githubusercontent.com', 'audience' => 'coolify', 'subject' => "repo:$side/shop:ref:refs/heads/main", 'abilities' => ['read'], 'token_ttl_minutes' => 15]);
        $this->of['api_token'] = $this->user->createToken("$side token", ['read'], teamId: $this->team->id)->accessToken;
        $this->of['proxy_version'] = ProxyConfigurationVersion::forceCreate(['uuid' => "$side-proxy", 'server_id' => $this->of['server']->id, 'configuration' => "# hush-$side-proxy", 'hash' => md5($side), 'source' => 'manual', 'applied_at' => now()]);
        $this->of['cleanup'] = DockerCleanupExecution::forceCreate(['uuid' => "$side-cleanup", 'server_id' => $this->of['server']->id, 'status' => 'success', 'message' => "$side cleanup"]);
    }

    private function resources(): void
    {
        [$side, $team] = [$this->side, ['team_id' => $this->team->id]];
        $project = $this->of['project'] = Project::factory()->create($team + ['uuid' => "$side-project", 'name' => "$side project"]);
        $environment = $this->of['environment'] = $project->environments()->sole();
        $environment->forceFill(['uuid' => "$side-environment"])->save();
        $location = ['environment_id' => $environment->id, 'destination_id' => $this->of['destination']->id, 'destination_type' => $this->of['destination']->getMorphClass()];
        $application = $this->of['application'] = Application::factory()->create($location + ['uuid' => "$side-application", 'name' => "$side application", 'status' => 'running:healthy', 'fqdn' => "https://$side.example.com", 'manual_webhook_secret_github' => "hush-$side-manual", 'http_basic_auth_password' => "hush-$side-basic"]);
        $service = $this->of['service'] = Service::factory()->create($location + ['uuid' => "$side-service", 'name' => "$side service", 'server_id' => $this->of['server']->id, 'docker_compose_raw' => "services:\n  web:\n    image: nginx\n    environment:\n      - TOKEN=hush-$side-compose\n  db:\n    image: postgres:17\n", 'docker_compose' => "services:\n  web:\n    image: nginx\n    environment:\n      - TOKEN=hush-$side-compose\n"]);
        $database = $this->of['database'] = StandalonePostgresql::forceCreate($location + ['uuid' => "$side-database", 'name' => "$side database", 'postgres_user' => 'app', 'postgres_password' => "hush-$side-postgres", 'postgres_db' => 'app', 'status' => 'running:healthy']);
        $this->of['service_application'] = ServiceApplication::forceCreate(['uuid' => "$side-web", 'name' => 'web', 'service_id' => $service->id, 'image' => 'nginx', 'status' => 'running:healthy']);
        $part = $this->of['service_database'] = ServiceDatabase::forceCreate(['uuid' => "$side-db", 'name' => 'db', 'service_id' => $service->id, 'image' => 'postgres:17', 'status' => 'running:healthy']);
        foreach (['application' => $application, 'service' => $service, 'database' => $database] as $name => $resource) {
            $resource->tags()->attach($this->of['tag']);
            $this->of["{$name}_env"] = $resource->environment_variables()->create(['key' => 'TOKEN', 'value' => "hush-$side-$name", 'is_preview' => false]);
        }
        foreach (['team' => [], 'project' => ['project_id' => $project->id], 'environment' => ['project_id' => $project->id, 'environment_id' => $environment->id], 'server' => ['server_id' => $this->of['server']->id]] as $type => $owner) {
            $this->of["{$type}_variable"] = SharedEnvironmentVariable::create($team + $owner + ['type' => $type, 'key' => strtoupper("{$side}_$type"), 'value' => "hush-$side-shared"]);
        }
        foreach (['volume' => $application, 'database_volume' => $database, 'service_volume' => $this->of['service_application']] as $name => $owner) {
            $this->of[$name] = LocalPersistentVolume::forceCreate(['uuid' => "$side-$name", 'name' => "$side-$name", 'mount_path' => '/data', 'resource_type' => $owner->getMorphClass(), 'resource_id' => $owner->id]);
        }
        $this->of['file'] = LocalFileVolume::forceCreate(['uuid' => "$side-file", 'fs_path' => "/data/coolify/applications/$side/file", 'mount_path' => '/etc/file', 'content' => "hush-$side-file", 'is_directory' => false, 'resource_type' => $application->getMorphClass(), 'resource_id' => $application->id]);
        foreach (['task' => ['application_id' => $application->id], 'service_task' => ['service_id' => $service->id]] as $name => $owner) {
            $this->of[$name] = ScheduledTask::forceCreate($team + $owner + ['uuid' => "$side-$name", 'name' => "$side $name", 'command' => "echo $side", 'frequency' => 'daily', 'container' => 'web', 'enabled' => true]);
            $this->of["{$name}_execution"] = ScheduledTaskExecution::forceCreate(['uuid' => "$side-$name-execution", 'scheduled_task_id' => $this->of[$name]->id, 'status' => 'success', 'message' => "hush-$side-output"]);
        }
        $this->of['backup'] = ScheduledDatabaseBackup::forceCreate($team + ['uuid' => "$side-backup", 'enabled' => true, 'frequency' => 'daily', 'database_type' => $database->getMorphClass(), 'database_id' => $database->id]);
        $this->of['part_backup'] = ScheduledDatabaseBackup::forceCreate($team + ['uuid' => "$side-part-backup", 'enabled' => true, 'frequency' => 'daily', 'database_type' => $part->getMorphClass(), 'database_id' => $part->id]);
        foreach (['volume', 'database_volume', 'service_volume'] as $name) {
            $this->of["{$name}_backup"] = ScheduledVolumeBackup::forceCreate($team + ['uuid' => "$side-$name-backup", 'enabled' => true, 'frequency' => 'daily', 'backupable_type' => $this->of[$name]->getMorphClass(), 'backupable_id' => $this->of[$name]->id]);
        }
        $this->of['link'] = ResourceLink::forceCreate(['uuid' => "$side-link", 'environment_id' => $environment->id, 'source_type' => $application->getMorphClass(), 'source_id' => $application->id, 'target_type' => $database->getMorphClass(), 'target_id' => $database->id, 'label' => $side]);
        $this->of['star'] = Star::forceCreate(['user_id' => $this->user->id, 'starrable_type' => $application->getMorphClass(), 'starrable_id' => $application->id, 'position' => 0]);
    }

    private function history(): void
    {
        [$side, $application] = [$this->side, $this->of['application']];
        $this->of['backup_execution'] = ScheduledDatabaseBackupExecution::forceCreate(['uuid' => "$side-backup-execution", 'scheduled_database_backup_id' => $this->of['backup']->id, 'status' => 'success', 'database_name' => $side, 'filename' => "/data/coolify/backups/$side.dmp", 'size' => 10]);
        $this->of['volume_execution'] = ScheduledVolumeBackupExecution::forceCreate(['uuid' => "$side-volume-execution", 'scheduled_volume_backup_id' => $this->of['volume_backup']->id, 'status' => 'success', 'filename' => "/data/coolify/backups/$side.tar.gz", 'size' => 10]);
        $this->of['deployment'] = ApplicationDeploymentQueue::forceCreate(['application_id' => (string) $application->id, 'deployment_uuid' => "$side-deployment", 'status' => 'finished', 'commit' => str_repeat('ab12', 10), 'pull_request_id' => 0, 'server_id' => $this->of['server']->id, 'server_name' => "$side server", 'application_name' => "$side application", 'destination_id' => (string) $this->of['destination']->id, 'logs' => json_encode([['command' => null, 'output' => "hush-$side-log", 'type' => 'stdout', 'timestamp' => now()->toIso8601String(), 'hidden' => true, 'batch' => 1, 'order' => 1]])]);
        $this->of['preview'] = ApplicationPreview::forceCreate(['uuid' => "$side-preview", 'application_id' => $application->id, 'pull_request_id' => 40 + $application->id, 'pull_request_html_url' => "https://github.com/$side/shop/pull/1", 'fqdn' => "https://pr.$side.example.com"]);
        $this->of['config_link'] = EnvironmentConfigLink::forceCreate(['uuid' => "$side-config", 'environment_id' => $this->of['environment']->id, 'mode' => 'api', 'file_path' => 'coolify.json', 'auto_apply' => true]);
        $this->of['revision'] = EnvironmentConfigRevision::forceCreate(['uuid' => "$side-revision", 'link_id' => $this->of['config_link']->id, 'trigger' => 'api', 'status' => 'waiting_approval', 'file_hash' => $side, 'state_hash' => $side, 'format_version' => 1, 'file_contents' => '{"version":1,"resources":{}}', 'plan' => ['changes' => [['key' => 'old', 'kind' => 'remove']]]]);
        $sbom = ImageSbom::forceCreate(['server_id' => $this->of['server']->id, 'image_id' => 'sha256:'.str_repeat('a', 64), 'platform' => 'linux/amd64', 'packages' => [['name' => "$side-package", 'version' => '1', 'type' => 'deb']], 'last_used_at' => now()]);
        $this->of['scan'] = ImageScan::forceCreate(['uuid' => "$side-scan", 'server_id' => $this->of['server']->id, 'image_sbom_id' => $sbom->id, 'image_id' => $sbom->image_id, 'resource_type' => $application->getMorphClass(), 'resource_id' => $application->id, 'image_ref' => "$side/image", 'status' => 'completed', 'summary' => [], 'findings' => [], 'scanned_at' => now()]);
        foreach (['server', 'application', 'database', 'service'] as $name) {
            $id = DB::table('activity_log')->insertGetId(['log_name' => 'default', 'description' => json_encode([['type' => 'stdout', 'output' => "hush-$side-activity", 'order' => 1, 'batch' => 1, 'timestamp' => now()->toIso8601String()]]), 'properties' => json_encode(['type_uuid' => "$side-$name", 'status' => 'finished', 'team_id' => $this->team->id]), 'created_at' => now(), 'updated_at' => now()]);
            $this->of[$name === 'server' ? 'activity' : "{$name}_activity"] = (new class extends Model {})->forceFill(['id' => $id]);
        }
    }

    /**
     * Fields of a request that name a record, with the value for this side, in one group for each kind of record.
     *
     * @return array<string, array<string, mixed>>
     */
    public function fields(string $uri): array
    {
        $part = fn (array $texts): string => array_find($texts, fn (string $kind, string $text): bool => str_contains($uri, $text)) ?? 'application';
        $subject = $part(['persistent-storage/file' => 'file', 'persistent-storage' => 'volume', 'volume-backup' => 'volume_execution', 'storage-backups' => 'service_volume_backup', 'backups' => 'backup_execution',
            'scheduled-tasks' => 'task_execution', 'private-key' => 'key', 'cloud-provider' => 'cloud_token', 'tags' => 'tag', 'preview' => 'preview', 'members' => 'user', 'api-tokens' => 'api_token', 'deployments' => 'deployment',
            'domains' => 'service_application', 'servers' => 'destination', 'destinations' => 'destination', 'storages' => 'backup', 'star' => 'star', 'team' => 'team', 'links' => 'application', 'vulnerabilities' => 'scan', 'environment-variables' => 'application_env']);
        $kinds = [
            'server' => 'server', 'destination' => 'destination', 'private_key' => 'key', 'environment' => 'environment', 'application' => 'application', 'integration_token' => 'integration', 'cloudflare_integration_token' => 'integration',
            'project' => 'project', 'resource' => 'application', 'storage' => 's3', 's3_storage' => 's3', 'source' => 'github', 'gitea_app' => 'gitea', 'gitlab_app' => 'gitlab', 'github_app' => 'github', 'cloud_provider_token' => 'cloud_token',
            'execution' => $subject, 'backup' => 'backup', 'task' => 'task', 'env' => 'application_env', 'database' => 'database', 'service' => 'service', 'tag' => 'tag', 'read_server' => 'server', 'to_server' => 'server', 'to_project' => 'project',
            'to_environment' => 'environment', 'service_application' => 'service_application', 'new_storage' => 's3', 'new_private_key' => 'key', 'member' => 'user', 'user' => 'user', 'team' => 'team', 'token' => 'api_token', 'revision' => 'revision',
            'invitation' => 'invitation', 'owner' => 'service_application', 'preview' => 'preview', 'scope' => 'project', 'build_server' => 'server', 'volume' => 'volume', 'file' => 'file', 'scan' => 'scan', 'activity' => 'activity', 'cloud_init_script' => 'script',
        ];
        $fields = [
            'id' => ['id' => $this->of[$subject]->id, 'ids' => [$this->of[$subject]->id]],
            'uuid' => ['uuid' => $this->of[$subject]->uuid ?? "$this->side-$subject", 'uuids' => [$this->of[$subject]->uuid ?? "$this->side-$subject"]],
            'names' => ['deployment_uuid' => "$this->side-deployment", 'pull_request_id' => $this->of['preview']->pull_request_id, 'pullRequestId' => $this->of['preview']->pull_request_id, 'starIds' => [$this->of['star']->id]],
            'records' => ['server' => $this->of['server']->id, 'destination' => $this->of['destination']->uuid, 'resource' => "$this->side-application", 'source' => $this->of['github']->uuid],
        ];
        foreach ($kinds as $name => $kind) {
            $record = $this->of[$kind];
            $uuid = $record->uuid ?? "$this->side-$kind";
            $fields[$kind] = ($fields[$kind] ?? []) + ["{$name}_id" => $record->id, Str::camel("{$name}_id") => $record->id, "{$name}_uuid" => $uuid, Str::camel("{$name}_uuid") => $uuid];
        }

        return $fields;
    }
}
