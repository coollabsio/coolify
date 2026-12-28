<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentConfigRevision;
use App\Models\GithubApp;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\NotificationThrottle;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledTask;
use App\Models\ScheduledVolumeBackup;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\Team;
use App\Models\TeamInvitation;
use App\Models\User;
use App\Notifications\Server\DockerCleanupFailed;
use App\Notifications\Server\HighDiskUsage;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

/*
 * Each entry of `classes` is a notification class below App\Notifications with its cases: arguments by constructor
 * parameter name, and the model that is notified when it is not the team. LaravelGoNotificationsTest.php finds the
 * classes itself, so a new class without a case fails there. `events` has the broadcast events below App\Events.
 */

$model = fn (string $name, int $id): array => ['model' => $name, 'id' => $id];
$settings = fn (array $values): Closure => fn () => InstanceSettings::find(0)->update($values);
$row = fn (string $table, int $id, array $values): Closure => fn () => DB::table($table)->where('id', $id)->update($values);
$server = $model('Server', 1);
$application = $model('Application', 1);
$user = $model('User', 3);
$text = "Line 1 <b>\"é\"</b> & 'x'\nLine *2* `code` [link](https://x.example.com) ".str_repeat('lang ', 60);
$cases = fn (array $shared, array $cases): array => array_map(fn (array $case): array => ['args' => ($case['args'] ?? []) + $shared] + $case, $cases);
$databaseBackup = ['backup' => $model('ScheduledDatabaseBackup', 1), 'database' => $model('StandalonePostgresql', 1), 'database_name' => 'shop_db'];
$serviceBackup = ['backup' => $model('ScheduledDatabaseBackup', 2), 'database' => $model('ServiceDatabase', 1)];
$deployment = ['application' => $application, 'deployment_uuid' => 'deployment-1'];
$deployments = [
    'an application' => [],
    'a deployment with a commit' => ['args' => ['deployment' => $model('ApplicationDeploymentQueue', 1)]],
    'a pull request' => ['args' => ['preview' => $model('ApplicationPreview', 1), 'deployment_uuid' => 'deployment-2', 'deployment' => $model('ApplicationDeploymentQueue', 2)]],
    'an application without a domain' => ['args' => ['application' => $model('Application', 2)]],
];
$resources = [
    'an application' => $application,
    'an application without a domain' => $model('Application', 2),
    'a preview' => $model('ApplicationPreview', 1),
    'a part of a service' => $model('ServiceApplication', 1),
    'a database of a service' => $model('ServiceDatabase', 1),
    'a database' => $model('StandalonePostgresql', 1),
];
$volumes = ['a volume' => 1, 'a directory' => 2, 'a volume that is gone' => 3];
$patch = fn (string $name, string $risk = '', array $more = []): array => ['package' => $name, 'current_version' => '1.0<1>', 'new_version' => '1.1', 'risk' => $risk ?: null, ...$more];
$patches = ['osId' => 'ubuntu', 'package_manager' => 'apt', 'total_updates' => 7, 'security_updates' => 2, 'reboot_required' => true, 'updates' => [
    $patch('docker-ce', 'container', ['architecture' => 'amd64', 'repository' => 'noble', 'security' => true]), $patch('linux-kernel', 'server'), $patch('openssl', 'service'),
    $patch('containerd', 'container'), $patch('curl'), $patch('vim_*tiny*'), $patch('zlib'),
]];
$outdated = fn (int $id, array $info): array => $model('Server', $id) + ['outdatedInfo' => $info];
$why = fn (string $id, ?float $score, string $severity, ?string $signal): array => ['title' => "Overflow in *libpq* $id", 'display_id' => $id, 'link' => null, 'score' => $score, 'severity' => $severity, 'signal' => $signal];
$problem = fn (string $id, array $more = [], ?string $type = null, string $sentence = ''): array => ['finding' => ['id' => $id, 'aliases' => [], 'severity' => 'high', 'package' => 'openssl', 'version' => '3.0.1', 'type' => 'deb', 'fixedIn' => '3.0.2', 'fixState' => 'fixed',
    'kev' => false, 'epss' => 0.5, 'risk' => 5.5, 'cvssScore' => 7.5, 'title' => "Overflow in *libpq* $id", 'displayId' => $id, 'namespace' => 'debian', ...$more], ...($type === null ? [] : ['action' => ['type' => $type, 'sentence' => $sentence]])];
$resource = fn (string $name, ?string $url, ?string $action, array $why = []): array => ['name' => $name, 'uuid' => 'uuid-'.md5($name), 'url' => $url, 'status' => 'update_available', 'badge' => 'Security update', 'action' => $action, 'why' => $why];

// Settings of the team or the instance for the cases in `delivery`.
$channels = ['discord', 'slack', 'telegram', 'pushover', 'ntfy', 'gotify', 'webhook'];
$team = fn (string $channel, array $values): Closure => function () use ($channel, $values) {
    $settings = Team::find(30)->{$channel.'NotificationSettings'};
    foreach ($values as $column => $value) {
        $settings->setAttribute($column, $value);
    }
    $settings->save();
};
$only = function (?string $channel) use ($channels) {
    foreach (array_diff([...$channels, 'email'], [$channel]) as $other) {
        DB::table("{$other}_notification_settings")->where('team_id', 30)->update($other === 'email' ? ['use_instance_email_settings' => false] : ["{$other}_enabled" => false]);
    }
};
$rootWebhook = fn () => Team::find(0)->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root']);
$own = ['use_instance_email_settings' => false, 'resend_enabled' => true, 'resend_api_key' => 're_team', 'smtp_from_address' => 'shop@customer.net', 'smtp_from_name' => 'Shöp'];
$ownResend = function () use ($only, $team, $own, $rootWebhook) {
    $only(null);
    $rootWebhook();
    $team('email', $own)();
};
$ownSmtp = fn (string $host, array $values = []): Closure => function (int $port) use ($only, $team, $own, $host, $values) {
    $only(null);
    InstanceSettings::find(0)->update(['webhook_allow_localhost' => true, 'webhook_allowed_internal_hosts' => ['127.0.0.1']]);
    $team('email', ['resend_enabled' => false, 'smtp_enabled' => true, 'smtp_host' => $host, 'smtp_port' => $port, 'smtp_encryption' => 'none', 'smtp_username' => 'me', 'smtp_password' => 'pass', ...$values] + $own)();
};
$instanceSmtp = fn (array $values): Closure => fn (int $port) => InstanceSettings::find(0)->update(['resend_enabled' => false, 'smtp_enabled' => true, 'smtp_host' => '127.0.0.1', 'smtp_port' => $port, 'smtp_encryption' => 'none',
    'smtp_from_address' => 'coolify@instance.net', 'smtp_from_name' => 'Coolify "é"', ...$values]);
$refused = fn (int $status, array $body): array => [['match' => 'POST http://api.resend.com', 'status' => $status, 'body' => $body]];
$message = ['args' => ['server' => $server, 'message' => 'Docker <ok>']];
$failures = [
    'an invalid key' => $refused(401, ['statusCode' => 401, 'name' => 'validation_error', 'message' => 'API key is invalid']),
    'a restricted key' => $refused(401, ['statusCode' => 401, 'name' => 'restricted_api_key', 'message' => 'Only sending']),
    'a domain that is not verified' => $refused(403, ['statusCode' => 403, 'name' => 'validation_error', 'message' => 'The customer.net domain is not verified']),
    'a request that is not valid' => $refused(422, ['statusCode' => 422, 'name' => 'validation_error', 'message' => 'Invalid `to` field']),
    'too many requests' => $refused(429, ['statusCode' => 429, 'name' => 'rate_limit_exceeded', 'message' => 'Too many']),
    'a used quota' => $refused(429, ['statusCode' => 429, 'name' => 'daily_quota_exceeded', 'message' => 'Quota']),
    'an error of Resend' => $refused(500, ['statusCode' => 500, 'name' => 'application_error', 'message' => 'Oops 10.0.0.1']),
    'an unknown error' => $refused(400, ['statusCode' => 400, 'name' => 'new_error', 'message' => 'New']),
    'an answer without an ID' => $refused(200, []),
];

return [
    // Classes that stay in PHP, with the reason.
    'php' => [],

    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.instance.net', 'resend_enabled' => true, 'resend_api_key' => 're_instance', 'resend_from_address' => 'coolify@instance.net', 'resend_from_name' => 'My "Coolify"']);
        Team::factory()->create(['id' => 0]);
        $team = Team::factory()->create(['id' => 30, 'name' => 'Shop *team* <x>']);
        $on = ['discord_enabled' => true, 'discord_webhook_url' => 'https://discord.com/api/webhooks/1/secret', 'discord_ping_enabled' => true, 'slack_enabled' => true, 'slack_webhook_url' => 'https://hooks.slack.com/services/T/B/secret',
            'telegram_enabled' => true, 'telegram_token' => '12:abc', 'telegram_chat_id' => '-100', 'pushover_enabled' => true, 'pushover_user_key' => 'user', 'pushover_api_token' => 'token',
            'ntfy_enabled' => true, 'ntfy_url' => 'https://ntfy.customer.net', 'ntfy_topic' => 'alerts', 'gotify_enabled' => true, 'gotify_url' => 'https://gotify.customer.net', 'gotify_token' => 'token',
            'webhook_enabled' => true, 'webhook_url' => 'https://hooks.customer.net/x', 'use_instance_email_settings' => true];
        foreach (['discord', 'slack', 'telegram', 'pushover', 'ntfy', 'gotify', 'webhook', 'email'] as $channel) {
            $settings = $team->{$channel.'NotificationSettings'};
            foreach (Schema::getColumnListing($settings->getTable()) as $column) {
                if (str_ends_with($column, "_{$channel}_notifications")) {
                    $settings->setAttribute($column, true);
                } elseif (str_ends_with($column, '_thread_id')) {
                    $settings->setAttribute($column, (string) (crc32($column) % 1000));
                } elseif (isset($on[$column])) {
                    $settings->setAttribute($column, $on[$column]);
                }
            }
            $settings->save();
        }

        $project = Project::factory()->create(['id' => 1, 'uuid' => 'project-1', 'name' => 'Shop & co', 'team_id' => 30]);
        $environment = $project->environments()->first();
        $environment->update(['name' => 'production']);
        Environment::query()->whereKey($environment->id)->update(['uuid' => 'environment-1']);
        $grant = fn (string $scope, ?string $uuid, string ...$levels): string => json_encode([['scope' => $scope, 'uuid' => $uuid, 'levels' => $levels]]);
        foreach ([1 => ['owner', null], 2 => ['admin', null], 3 => ['member', null], 4 => ['member', $grant('project', 'project-1', 'read')], 5 => ['member', $grant('project', 'project-1', 'read', 'read:sensitive')],
            6 => ['member', $grant('project', 'project-1', 'write')], 7 => ['member', $grant('team', null, 'read')], 8 => ['member', json_encode([])], 9 => ['member', $grant('resource', 'application-1', 'write')],
            10 => ['member', $grant('environment', 'environment-9', 'write')]] as $id => [$role, $access]) {
            $team->members()->attach(User::factory()->create(['id' => $id, 'name' => "User $id", 'email' => "$role-$id@team.net"]), ['role' => $role, 'access' => $access]);
        }

        $key = PrivateKey::factory()->create(['team_id' => 30]);
        foreach ([1 => 'Web <1> *x*', 2 => 'worker', 3 => 'edge'] as $id => $name) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'team_id' => 30, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
            DB::table('servers')->where('id', $id)->update(['name' => $name]);
        }
        $destination = ['destination_type' => StandaloneDocker::class, 'destination_id' => StandaloneDocker::where('server_id', 1)->value('id') ?? StandaloneDocker::factory()->create(['server_id' => 1])->id];
        $place = ['environment_id' => $environment->id, ...$destination];
        $github = GithubApp::forceCreate(['id' => 5, 'uuid' => 'github-5', 'name' => 'GitHub', 'team_id' => 30, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'is_public' => true]);
        Application::factory()->create(['id' => 1, 'uuid' => 'application-1', 'name' => 'Shop "api"', 'fqdn' => 'https://shop.example.com,https://www.example.com', 'git_repository' => 'acme/shop', 'source_type' => GithubApp::class, 'source_id' => $github->id, ...$place]);
        Application::factory()->create(['id' => 2, 'uuid' => 'application-2', 'name' => 'worker', 'fqdn' => null, 'git_repository' => 'https://git.example.com/acme/worker.git', ...$place]);
        ApplicationPreview::forceCreate(['id' => 1, 'uuid' => 'preview-1', 'application_id' => 1, 'pull_request_id' => 42, 'pull_request_html_url' => 'https://github.com/acme/shop/pull/42', 'fqdn' => 'https://42.shop.example.com', 'pending_approval_commit' => 'abcdef0123456789']);
        foreach ([1 => ['pull_request_id' => 0, 'commit' => 'abcdef0123456789abcdef0123456789abcdef01', 'commit_message' => "Fix <the> *cart*\n\nDetails"], 2 => ['pull_request_id' => 42, 'commit' => 'HEAD', 'commit_message' => null]] as $id => $values) {
            ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::forceCreate(['id' => $id, 'application_id' => '1', 'deployment_uuid' => "deployment-$id", 'status' => 'failed', 'server_id' => 1, ...$values]));
        }
        Service::factory()->create(['id' => 1, 'uuid' => 'service-1', 'name' => 'Stack', 'server_id' => 1, ...$place]);
        ServiceApplication::forceCreate(['id' => 1, 'service_id' => 1, 'uuid' => 'part-web', 'name' => 'web', 'fqdn' => 'https://stack.example.com', 'status' => 'exited']);
        ServiceDatabase::forceCreate(['id' => 1, 'service_id' => 1, 'uuid' => 'part-db', 'name' => 'db', 'image' => 'postgres:16', 'status' => 'exited']);
        StandalonePostgresql::create(['name' => 'Shop <db>', 'postgres_password' => 'secret', ...$place]);
        DB::table('standalone_postgresqls')->update(['uuid' => 'postgres-1']);
        StandaloneRedis::create(['name' => 'cache', 'redis_password' => 'secret', ...$place]);
        DB::table('standalone_redis')->update(['uuid' => 'redis-1']);
        foreach ([1 => ['database_type' => StandalonePostgresql::class], 2 => ['database_type' => ServiceDatabase::class, 'description' => 'Nightly']] as $id => $values) {
            ScheduledDatabaseBackup::forceCreate(['id' => $id, 'uuid' => "backup-$id", 'team_id' => 30, 'enabled' => true, 'frequency' => '0 2 * * *', 'missing_backup_notification_days' => 7, 'database_id' => 1, ...$values]);
        }
        LocalPersistentVolume::forceCreate(['id' => 50, 'name' => 'data_*1*', 'mount_path' => '/data', 'resource_type' => Application::class, 'resource_id' => 1]);
        LocalFileVolume::withoutEvents(fn () => LocalFileVolume::forceCreate(['id' => 50, 'uuid' => 'file-1', 'fs_path' => '/data/coolify/applications/1/files', 'mount_path' => '/files', 'is_directory' => true, 'resource_type' => ServiceApplication::class, 'resource_id' => 1]));
        foreach ([1 => [LocalPersistentVolume::class, 50], 2 => [LocalFileVolume::class, 50], 3 => [LocalPersistentVolume::class, 404]] as $id => [$type, $volume]) {
            ScheduledVolumeBackup::forceCreate(['id' => $id, 'uuid' => "volume-backup-$id", 'team_id' => 30, 'enabled' => true, 'frequency' => 'daily', 'missing_backup_notification_days' => 3, 'backupable_type' => $type, 'backupable_id' => $volume]);
            DB::table('scheduled_volume_backup_executions')->insert(['id' => $id, 'uuid' => "volume-execution-$id", 'scheduled_volume_backup_id' => $id, 'status' => 'failed', 'message' => "restart <failed>\n$id", 'created_at' => '2026-03-01 00:00:00']);
        }
        foreach ([1 => ['application_id' => 1], 2 => ['service_id' => 1], 3 => []] as $id => $values) {
            ScheduledTask::factory()->create(['id' => $id, 'uuid' => "task-$id", 'name' => "Clean <up> $id", 'team_id' => 30, ...$values]);
        }
        EnvironmentConfigLink::withoutEvents(fn () => EnvironmentConfigLink::factory()->create(['id' => 1, 'uuid' => 'config-link-1', 'environment_id' => $environment->id]));
        $changes = [['kind' => 'remove', 'key' => 'applications.api'], ['kind' => 'update', 'key' => 'x'], ['kind' => 'remove', 'key' => 'databases.db']];
        foreach ([1 => ['commit_sha' => 'abcdef0123456789', 'plan' => ['changes' => $changes], 'error' => "Unknown *key* \"x\" & <y>\nsee [docs](https://coolify.io/docs?a=1&b=2)"], 2 => ['error' => null]] as $id => $values) {
            EnvironmentConfigRevision::factory()->create(['id' => $id, 'uuid' => "revision-$id", 'link_id' => 1, ...$values]);
        }
        DB::table('docker_cleanup_executions')->insert(['id' => 1, 'uuid' => 'cleanup-1', 'server_id' => 1, 'status' => 'success']);
        TeamInvitation::forceCreate(['id' => 1, 'uuid' => 'invitation-1', 'team_id' => 30, 'email' => 'member-3@team.net', 'role' => 'member', 'link' => 'https://coolify.instance.net/invitations/invitation-1', 'via' => 'email']);
        DB::table('personal_access_tokens')->insert(['id' => 1, 'tokenable_type' => User::class, 'tokenable_id' => 1, 'team_id' => 30, 'name' => "Deploy 'A' & <b>", 'token' => str_repeat('a', 64), 'abilities' => '["read"]', 'expires_at' => '2026-03-05 10:00:00', 'created_at' => '2026-03-01 00:00:00']);
    },

    'classes' => [
        'ApiTokenExpiringNotification' => ['a token' => ['args' => ['token' => $model('PersonalAccessToken', 1)]]],
        'ApiTokenFailingNotification' => ['a token' => ['args' => ['token' => $model('PersonalAccessToken', 1), 'failedRequests' => 17, 'lastRequest' => 'PATCH /api/v1/<x> → 403']]],
        'Application\DeploymentFailed' => $cases($deployment, $deployments + [
            'a blocked deployment' => ['before' => $row('application_deployment_queues', 1, ['scan_gate_result' => json_encode(['blocked' => true, 'headline' => 'Deploy blocked: this image has 2 security problems.', 'headline_plain' => 'this image has *security* problems.'])])],
            'a deployment that an older version blocked' => ['before' => $row('application_deployment_queues', 1, ['scan_gate_result' => json_encode(['blocked' => true, 'headline' => 'this image has 2 problems'])])],
        ]),
        'Application\DeploymentSuccess' => $cases($deployment, $deployments),
        'Application\PreviewApprovalRequired' => ['a pull request' => ['args' => $deployment + ['preview' => $model('ApplicationPreview', 1)]]],
        'Application\RestartLimitReached' => array_map(fn (array $of): array => ['args' => ['resource' => $of]], array_slice($resources, 0, 4)),
        'Application\StatusChanged' => array_map(fn (array $of): array => ['args' => ['resource' => $of]], $resources),
        'Container\ContainerRestarted' => [
            'a container' => ['args' => ['name' => 'web_<1>', 'server' => $server]],
            'a container of an application' => ['args' => ['name' => 'web_1', 'server' => $server, 'url' => 'https://coolify.instance.net/x?a=1&b=2', 'restartedResource' => $application]],
        ],
        'Database\BackupFailed' => $cases($databaseBackup, [
            'a database' => ['args' => ['output' => $text]],
            'a manual backup in a service' => ['args' => $serviceBackup + ['output' => 'x', 'trigger' => 'manual']],
        ]),
        'Database\BackupMissing' => [
            'a schedule without a run' => ['args' => ['backup' => $model('ScheduledDatabaseBackup', 1), 'lastExecutionAt' => null]],
            'an old run' => ['args' => ['backup' => $model('ScheduledDatabaseBackup', 2), 'lastExecutionAt' => '2026-02-01 03:04:05']],
        ],
        'Database\BackupSuccess' => $cases($databaseBackup, ['a database' => [], 'a manual backup in a service' => ['args' => $serviceBackup + ['trigger' => 'manual']]]),
        'Database\BackupSuccessWithS3Warning' => $cases($databaseBackup + ['s3_error' => $text], ['a database' => [], 'a database of a service' => ['args' => $serviceBackup]]),
        'ImageScan\ExploitedProblemFound' => [
            'problems with a fix' => ['args' => ['owner' => $model('Application', 1), 'problems' => [
                $problem('CVE-2025-1', ['kev' => true, 'severity' => 'critical'], 'pull_latest', 'Pull the *latest* <build>.'), $problem('GHSA-aaaa-bbbb', ['displayId' => 'GHSA-aaaa-bbbb'], 'update_image', 'Update to 1.4.9.'),
                $problem('ELSA-1', ['cvssScore' => null], 'update_image', 'Update to 1.4.9.'), $problem('CVE-2025-2'),
            ]]],
            'a problem in a part of a service' => ['args' => ['owner' => $model('ServiceDatabase', 1), 'problems' => [$problem('CVE-2025-1')]]],
            'more problems than the email lists, without a check of the versions' => ['args' => ['owner' => $model('StandalonePostgresql', 1), 'problems' => array_map(fn (int $i): array => $problem("CVE-2025-$i", ['cvssScore' => $i / 2]) + ['incomplete' => $i === 3], range(1, 14))]],
            'a text that is too long' => ['before' => fn () => DB::table('applications')->where('id', 2)->update(['name' => str_repeat('worker_* ', 28)]), 'args' => ['owner' => $model('Application', 2), 'problems' => [$problem('CVE-2025-1', ['kev' => true], 'rebuild', str_repeat("Rebuild *it* & 'more'. ", 60))]]],
        ],
        'ImageScan\VulnerabilityDigest' => [
            'all parts' => ['args' => ['digest' => [
                'resources' => [
                    $resource('api_*1* <x>', 'https://coolify.instance.net/a?b=1&c=2', 'Update to 1.28. "now"', [$why('CVE-2025-1094', 8.1, 'HIGH', 'exploited'), $why('GHSA-aaaa-bbbb', null, 'critical', 'likely'), $why('ELSA-1', 7.0, 'low', null)]),
                    $resource(str_repeat('long name ', 30), null, null, array_map(fn (int $i): array => $why("CVE-2025-$i", $i / 3, 'medium', null), range(1, 9))),
                ],
                'ignores' => [['resource' => 'api', 'id' => 'CVE-1', 'package' => 'zlib', 'expires_at' => '2026-03-06'], ['resource' => null, 'id' => null, 'package' => 'curl', 'expires_at' => '2026-03-07']],
                'servers' => [['name' => 'Web <1>', 'url' => 'https://coolify.instance.net/server/1']],
            ]]],
            'more lines than fit' => ['args' => ['digest' => ['resources' => array_map(fn (int $i): array => $resource("api-$i", "https://coolify.instance.net/$i", str_repeat("Update $i. ", 12)), range(1, 60)), 'ignores' => [['resource' => 'api', 'id' => 'CVE-1', 'package' => null, 'expires_at' => '2026-03-06']], 'servers' => []]]],
        ],
        'Internal\GeneralNotification' => ['a message' => ['args' => ['message' => $text]], 'a failure' => ['args' => ['message' => 'Failed', 'success' => false]]],
        'ProjectConfig\ConfigApplyFailed' => ['an error' => ['args' => ['revision' => $model('EnvironmentConfigRevision', 1)]], 'no error text' => ['args' => ['revision' => $model('EnvironmentConfigRevision', 2)]]],
        'ProjectConfig\ConfigApprovalNeeded' => ['changes' => ['args' => ['revision' => $model('EnvironmentConfigRevision', 1)]], 'no changes' => ['args' => ['revision' => $model('EnvironmentConfigRevision', 2)]]],
        'ScheduledJobRecovered' => [
            'a backup' => ['args' => ['failureEvent' => 'backup_failure', 'title' => 'Backup of "shop" works again', 'webhookEvent' => 'backup_recovered', 'url' => 'https://coolify.instance.net/x?a=1&b=2', 'webhookData' => ['backup_uuid' => 'backup-1', 'x' => null], 'resource' => $application]],
            'a job without a resource' => ['args' => ['failureEvent' => 'docker_cleanup_failure', 'title' => 'Works', 'webhookEvent' => 'recovered']],
        ],
        'ScheduledTask\TaskFailed' => ['a task of an application' => ['args' => ['task' => $model('ScheduledTask', 1), 'output' => $text]], 'a task that is turned off' => ['args' => ['task' => $model('ScheduledTask', 2), 'output' => 'x', 'disabled' => true]], 'a task without a resource' => ['args' => ['task' => $model('ScheduledTask', 3), 'output' => 'x']]],
        'ScheduledTask\TaskSuccess' => ['a task of an application' => ['args' => ['task' => $model('ScheduledTask', 1), 'output' => $text]], 'a task of a service' => ['args' => ['task' => $model('ScheduledTask', 2), 'output' => '']], 'a task without a resource' => ['args' => ['task' => $model('ScheduledTask', 3), 'output' => 'x']]],
        'Server\AutomaticSecurityUpdatesFinished' => $cases(['server' => $server], [
            'installed' => ['args' => ['run' => ['failed' => false, 'started_at' => '2026-03-04 03:00:00', 'packages' => array_map(fn (int $i): string => "package-$i", range(1, 25)), 'errors' => [], 'reboot_required' => true]]],
            'nothing to do' => ['args' => ['run' => ['failed' => false, 'started_at' => '2026-03-04 03:00:00', 'packages' => [], 'errors' => [], 'reboot_required' => null]]],
            'failed' => ['args' => ['run' => ['failed' => true, 'started_at' => '2026-03-04 03:00:00', 'packages' => ['a', 'b'], 'errors' => ['one <x>', str_repeat('two ', 100), '3', '4', '5', '6'], 'reboot_required' => false]]],
        ]),
        'Server\DockerCleanupFailed' => ['a server' => ['args' => ['server' => $server, 'message' => $text]]],
        'Server\DockerCleanupSuccess' => ['a server' => ['args' => ['server' => $server, 'message' => $text]]],
        'Server\ForceDisabled' => ['a server' => ['args' => ['server' => $server]]],
        'Server\ForceEnabled' => ['a server' => ['args' => ['server' => $server]]],
        'Server\CloudServerDeletionFailed' => ['a server' => ['args' => ['provider' => 'Vultr', 'cloudServerId' => 'abc-1', 'teamId' => 30, 'errorMessage' => 'not <found>']]],
        'Server\HetznerDeletionFailed' => ['a server' => ['args' => ['hetznerServerId' => 77, 'teamId' => 30, 'errorMessage' => 'not <found>']]],
        'Server\HighDiskUsage' => ['a server' => ['args' => ['server' => $server, 'disk_usage' => 91, 'server_disk_usage_notification_threshold' => 80]]],
        'Server\HostKeyChanged' => ['a server' => ['args' => ['server' => $server]]],
        'Server\Reachable' => ['a server' => ['args' => ['server' => $server], 'cache' => ['server-reachable:1', 'server-reachable:1:timer']]],
        'Server\ServerPatchCheck' => $cases(['server' => $server], [
            'updates' => ['args' => ['patchData' => $patches]],
            'updates and automatic security updates' => ['before' => $row('server_settings', 1, ['is_auto_security_updates_enabled' => true, 'auto_security_updates_time' => '03:30']), 'args' => ['patchData' => $patches]],
            'updates without a count of security updates' => ['args' => ['patchData' => ['updates' => [$patch('curl')], 'security_updates' => null, 'total_updates' => 1] + $patches]],
            'an error' => ['args' => ['patchData' => ['osId' => 'arch', 'package_manager' => 'pacman', 'error' => 'locked <x>']]],
        ]),
        'Server\TraefikVersionOutdated' => ['servers' => ['args' => ['servers' => [
            $outdated(1, ['current' => '3.5.0', 'latest' => '3.5.6', 'type' => 'patch_update', 'newer_branch_target' => 'v3.6', 'newer_branch_latest' => '3.6.2']),
            $outdated(2, ['current' => 'v3.4.0', 'latest' => '3.4.9', 'type' => 'minor_upgrade', 'upgrade_target' => 'v3.6']),
            $outdated(3, ['current' => '3.6.0', 'latest' => '3.6.2', 'type' => 'patch_update']),
        ]]], 'a patch' => ['args' => ['servers' => [$outdated(3, ['current' => '3.6.0', 'latest' => '3.6.2'])]]]],
        'Server\Unreachable' => ['a server' => ['args' => ['server' => $server], 'cache' => ['server-unreachable:1', 'server-unreachable:1:timer']]],
        'SslExpirationNotification' => ['two databases' => ['args' => ['resources' => [$model('StandalonePostgresql', 1), $model('StandaloneRedis', 1)]]]],
        'Test' => ['every channel' => [], 'a ping on Discord' => ['args' => ['channel' => 'discord', 'ping' => true]], 'one email address' => ['args' => ['channel' => 'email', 'emails' => 'other@customer.net']]],
        'TransactionalEmails\EmailChangeVerification' => ['a new address' => ['notifiable' => $user, 'args' => ['user' => $user, 'verificationCode' => '123456', 'newEmail' => 'new@customer.net', 'expiresAt' => '2026-03-04 05:16:07']]],
        'TransactionalEmails\InvitationLink' => ['a user' => ['notifiable' => $user, 'args' => ['user' => $user]]],
        'TransactionalEmails\ResetPassword' => ['a user' => ['notifiable' => $user, 'args' => ['token' => hash('sha256', 'x')]]],
        'TransactionalEmails\Test' => ['an address' => ['args' => ['emails' => 'other@customer.net']], 'the name of notifications' => ['args' => ['emails' => 'other@customer.net', 'isTransactionalEmail' => false, 'usesNotificationSender' => true]]],
        'VolumeBackup\BackupFailed' => array_map(fn (int $id): array => ['args' => ['backup' => $model('ScheduledVolumeBackup', $id), 'output' => $text]], $volumes),
        'VolumeBackup\BackupMissing' => array_map(fn (int $id): array => ['args' => ['backup' => $model('ScheduledVolumeBackup', $id), 'lastExecutionAt' => $id === 1 ? null : '2026-02-01 03:04:05']], $volumes),
        'VolumeBackup\BackupSuccess' => array_map(fn (int $id): array => ['args' => ['backup' => $model('ScheduledVolumeBackup', $id)] + [[], ['warning' => $text], ['warning' => 'S3 <x>', 'uploadFailed' => true]][$id - 1]], $volumes),
        'VolumeBackup\RecoveryFailed' => array_map(fn (int $id): array => ['args' => ['execution' => $model('ScheduledVolumeBackupExecution', $id)]], $volumes),
    ],

    // The broadcast events below App\Events. Reverb is a stub.
    'events' => array_map(fn (array $args): array => ['a team' => ['args' => $args], 'no team' => ['args' => ['teamId' => null] + $args, 'sent' => false]], [
        'ApplicationConfigurationChanged' => ['teamId' => 30],
        'ApplicationStatusChanged' => ['teamId' => 0],
        'BackupCreated' => ['teamId' => 30],
        'CloudflareTunnelConfigured' => ['teamId' => 30],
        'DatabaseProxyStopped' => ['teamId' => 30],
        'DeploymentQueueChanged' => ['teamId' => 30],
        'FileStorageChanged' => ['teamId' => 30],
        'ImageScanUpdated' => ['teamId' => 30, 'resourceUuid' => 'application-1', 'scanUuid' => 'scan/1', 'final' => false],
        'ProxyStatusChangedUI' => ['teamId' => 30, 'activityId' => 7],
        'ScheduledTaskDone' => ['teamId' => 30],
        'ServerPatchCheckFinished' => ['teamId' => 30, 'serverUuid' => 'server-1'],
        'ServerValidated' => ['teamId' => 30, 'serverUuid' => 'server-1'],
        'ServiceChecked' => ['teamId' => 30],
        'ServiceStatusChanged' => ['teamId' => 30],
        'TestEvent' => ['teamId' => 30],
    ]) + [
        'ApplicationStopFailed' => ['a team' => ['args' => ['teamId' => 30, 'applicationUuid' => 'application-1', 'message' => "The server ü \"1\" is not reachable.\nTry again."]]],
        'DnsRecordConfigurationFinished' => [
            'a created record' => ['args' => ['teamId' => 30, 'resourceType' => 'App\Models\Application', 'resourceId' => 1, 'hostname' => 'app.example.com', 'successful' => true, 'credential' => 'Cloudflare', 'message' => 'ü']],
            'a conflict' => ['args' => ['teamId' => 30, 'resourceType' => null, 'resourceId' => '5', 'hostname' => 'app.example.com', 'successful' => false, 'credential' => '', 'message' => '', 'conflict' => ['zone_id' => 3, 'record_id' => 'r1', 'current' => '10.0.0.1', 'proposed' => '10.0.0.2']]],
        ],
        'DatabaseStatusChanged' => ['a user' => ['args' => ['userId' => 3]], 'no user' => ['args' => ['userId' => null], 'sent' => false]],
        'DeploymentLogUpdated' => ['a deployment' => ['args' => ['deploymentUuid' => 'deployment-1']]],
        'DockerCleanupDone' => [
            'an execution' => ['args' => ['execution' => $model('DockerCleanupExecution', 1)]],
            'an execution of a deleted server' => ['args' => ['execution' => $model('DockerCleanupExecution', 1)], 'before' => $row('servers', 1, ['deleted_at' => '2026-03-01 00:00:00']), 'sent' => false],
        ],
        'SentinelRestarted' => ['a version' => ['args' => ['server' => $server, 'version' => '1.2']], 'no version' => ['args' => ['server' => $server]]],
        'SentinelSynchronized' => ['a server' => ['args' => ['server' => $server]], 'a refusal of Reverb' => ['args' => ['server' => $server], 'http' => [['match' => 'POST ', 'status' => 500, 'body' => 'no']]]],
        'TransferFinishChanged' => ['a server' => ['args' => ['server' => $server]]],
    ],

    // How a notification gets to the channels and the members.
    'delivery' => [
        'Server\DockerCleanupSuccess' => [
            'does not use a channel without the event' => $message + ['before' => fn () => collect(['discord', 'telegram', 'email'])->each(fn (string $channel) => $team($channel, ["docker_cleanup_success_{$channel}_notifications" => false])())],
            'does not use a channel that is off' => $message + ['before' => fn () => $only('slack')],
            'sends nothing without a channel' => $message + ['before' => fn () => $only(null), 'sent' => false],
            'does not use settings that are not complete' => $message + ['before' => fn () => collect(['discord' => 'discord_webhook_url', 'slack' => 'slack_webhook_url', 'telegram' => 'telegram_chat_id', 'pushover' => 'pushover_api_token', 'ntfy' => 'ntfy_topic', 'gotify' => 'gotify_token'])->each(fn (string $column, string $channel) => $team($channel, [$column => null])())],
            'signs in to ntfy with a password' => $message + ['before' => fn () => [$only('ntfy'), $team('ntfy', ['ntfy_auth_method' => 'basic', 'ntfy_username' => 'me', 'ntfy_password' => 'pass', 'ntfy_priority_success_events' => 4])()]],
            'signs in to ntfy with a token' => $message + ['before' => fn () => [$only('ntfy'), $team('ntfy', ['ntfy_auth_method' => 'token', 'ntfy_token' => 'tk_1'])()]],
            'sends no email without a provider' => $message + ['before' => fn () => [$only('email'), InstanceSettings::find(0)->update(['resend_enabled' => false])], 'sent' => false],
            'sends no email when no member has access to the whole team' => $message + ['before' => fn () => [$only('email'), DB::table('team_user')->where('team_id', 30)->update(['role' => 'member', 'access' => '[]'])], 'sent' => false],
            'sends through the key of the team' => $message + ['before' => $ownResend],
            ...collect($failures)->mapWithKeys(fn (array $http, string $name): array => ["reports $name of the instance" => $message + ['http' => $http, 'before' => fn () => [$only('email'), $rootWebhook()]]]),
            ...collect($failures)->mapWithKeys(fn (array $http, string $name): array => ["reports $name of the team" => $message + ['http' => $http, 'before' => $ownResend]]),
            'turns the email of the team off after three failures' => $message + ['http' => $failures['an invalid key'], 'before' => fn () => [$ownResend(), $team('webhook', ['webhook_enabled' => true])(), DB::table('email_notification_settings')->where('team_id', 30)->update(['failure_count' => 2])]],
            'resets the failures of the team after a success' => $message + ['before' => fn () => [$ownResend(), DB::table('email_notification_settings')->where('team_id', 30)->update(['failure_count' => 2])]],
            'sends through SMTP' => $message + ['smtp' => '', 'before' => fn (int $port) => [$only('email'), $instanceSmtp([])($port)]],
            'signs in to the SMTP server' => $message + ['smtp' => 'pass', 'before' => fn (int $port) => [$only('email'), $instanceSmtp(['smtp_username' => 'me', 'smtp_password' => 'pass', 'smtp_ehlo_domain' => 'mail.customer.net'])($port)]],
            'tries again when the SMTP server of the instance refuses the login' => $message + ['smtp' => 'other', 'before' => fn (int $port) => [$only('email'), $instanceSmtp(['smtp_username' => 'me', 'smtp_password' => 'pass'])($port)]],
            'sends through the SMTP server of the team' => $message + ['smtp' => 'pass', 'before' => $ownSmtp('127.0.0.1')],
            'counts a refused login on the SMTP server of the team' => $message + ['smtp' => 'other', 'before' => $ownSmtp('127.0.0.1')],
            'does not connect to a private SMTP host' => $message + ['smtp' => '', 'before' => fn (int $port) => [config(['constants.coolify.self_hosted' => false]), $ownSmtp('10.0.0.5')($port)], 'sent' => false],
            'does not connect to an SMTP host that is not valid' => $message + ['smtp' => '', 'before' => $ownSmtp('not a host'), 'sent' => false],
            'tries again when the SMTP host does not resolve' => $message + ['smtp' => '', 'before' => $ownSmtp('missing.invalid'), 'sent' => false],
        ],
        'Server\DockerCleanupFailed' => [
            'is not sent again within a day' => $message + ['before' => fn () => NotificationThrottle::query()->insert(['notifiable_type' => Server::class, 'notifiable_id' => 1, 'notification' => DockerCleanupFailed::class, 'sent_at' => '2026-03-03 05:30:00']), 'sent' => false],
            'is sent again after a day' => $message + ['before' => fn () => NotificationThrottle::query()->insert(['notifiable_type' => Server::class, 'notifiable_id' => 1, 'notification' => DockerCleanupFailed::class, 'sent_at' => '2026-03-03 04:30:00'])],
        ],
        'Server\HighDiskUsage' => ['uses the interval of the server' => ['args' => ['server' => $server, 'disk_usage' => 91, 'server_disk_usage_notification_threshold' => 80], 'before' => function () {
            DB::table('server_settings')->where('server_id', 1)->update(['server_disk_usage_notification_interval_hours' => 2]);
            NotificationThrottle::query()->insert(['notifiable_type' => Server::class, 'notifiable_id' => 1, 'notification' => HighDiskUsage::class, 'sent_at' => '2026-03-04 02:30:00']);
        }]],
        'Server\Reachable' => ['is sent once in an hour' => ['args' => ['server' => $server], 'before' => fn () => isEmailRateLimited('server-reachable:1'), 'sent' => false]],
        'Application\PreviewApprovalRequired' => ['is not sent after the approval' => ['args' => $deployment + ['preview' => $model('ApplicationPreview', 1)], 'before' => $row('application_previews', 1, ['pending_approval_commit' => null]), 'sent' => false]],
        'Internal\GeneralNotification' => ['has no email' => ['args' => ['message' => 'x'], 'before' => fn () => $only('email'), 'sent' => false]],
        'Test' => collect([...$channels, 'email'])->mapWithKeys(fn (string $channel): array => ["the channel $channel" => ['args' => ['channel' => $channel]]])->all() + [
            'shows an error of Resend' => ['args' => ['channel' => 'email', 'emails' => 'other@customer.net'], 'http' => $failures['an invalid key'], 'before' => $ownResend],
        ],
        'TransactionalEmails\ResetPassword' => [
            'through SMTP' => ['notifiable' => $user, 'args' => ['token' => 'abc'], 'smtp' => '', 'before' => $instanceSmtp([])],
            'without a provider' => ['notifiable' => $user, 'args' => ['token' => 'abc'], 'before' => $settings(['resend_enabled' => false]), 'sent' => false],
        ],
        'TransactionalEmails\EmailChangeVerification' => ['without a provider' => ['notifiable' => $user, 'args' => ['user' => $user, 'verificationCode' => '1', 'newEmail' => 'new@customer.net', 'expiresAt' => '2026-03-04 05:16:07'], 'before' => $settings(['resend_enabled' => false]), 'sent' => false]],
        'TransactionalEmails\InvitationLink' => ['without an invitation' => ['notifiable' => $user, 'args' => ['user' => $user], 'before' => fn () => TeamInvitation::query()->delete(), 'sent' => false]],
        'ProjectConfig\ConfigApplyFailed' => ['formats the text' => ['args' => ['revision' => $model('EnvironmentConfigRevision', 1)], 'before' => fn () => [$row('projects', 1, ['name' => '- Shop'])(), $row('environment_config_revisions', 1, ['error' => 'a **b** ![i](https://x.example.com/i.png) <b>'])()]]],
    ],
];
