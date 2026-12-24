<?php

use App\Jobs\CloseServerDataDirectoryJob;
use App\Jobs\GithubAppPermissionJob;
use App\Jobs\RemoveContainerJob;
use App\Models\GithubApp;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Support\Facades\DB;

$server = fn (int $id): array => ['server' => ['model' => 'Server', 'id' => $id]];
$app = ['github_app' => ['model' => 'GithubApp', 'id' => 7]];
$date = ['Date' => now()->toRfc7231String()];
$permissions = ['contents' => 'read', 'metadata' => 'read', 'pull_requests' => 'write', 'administration' => 'write'];

return [
    // These jobs must change nothing.
    'idle' => [
        'skips a non-root server',
        'skips a server that is not usable',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        $team = Team::factory()->create(['id' => 0]);
        $team->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root']);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        foreach ([0 => 'root', 1 => 'deploy', 2 => 'root'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'team_id' => 0, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
        DB::table('server_settings')->where('server_id', 2)->update(['is_usable' => false]);

        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]), $pem);
        $appKey = PrivateKey::factory()->create(['team_id' => 0, 'private_key' => $pem, 'is_git_related' => true]);
        GithubApp::forceCreate([
            'id' => 7, 'uuid' => 'github-app', 'name' => 'shop', 'team_id' => 0, 'private_key_id' => $appKey->id, 'app_id' => 1234, 'installation_id' => 99,
            'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'client_secret' => 'secret', 'webhook_secret' => 'secret', 'administration' => 'read',
        ]);
    },

    'cases' => [
        'removes a container on the Coolify host' => [
            'job' => RemoveContainerJob::class,
            'args' => ['serverId' => 0, 'containerName' => "web-1'; reboot; '"],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['outside']['ssh'])->not->toBeEmpty(),
        ],
        'removes a container with sudo' => [
            'job' => RemoveContainerJob::class,
            'args' => ['serverId' => 1, 'containerName' => 'web-1'],
            'outcome' => 'done',
        ],
        'tries a failed removal again after five minutes' => [
            'job' => RemoveContainerJob::class,
            'args' => ['serverId' => 0, 'containerName' => 'web-1'],
            'ssh' => [['match' => 'docker rm', 'stderr' => 'daemon is busy', 'exit_code' => 1]],
            'outcome' => 'retried',
            'check' => fn (array $result) => expect($result['retry after'])->toBe(300),
        ],
        'tries again when the server is missing' => [
            'job' => RemoveContainerJob::class,
            'args' => ['serverId' => 404, 'containerName' => 'web-1'],
            'outcome' => 'retried',
        ],

        'closes the data directory' => [
            'job' => CloseServerDataDirectoryJob::class,
            'args' => $server(0),
            'outcome' => 'done',
            'check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain('chmod 700'),
        ],
        'ignores a failed command' => [
            'job' => CloseServerDataDirectoryJob::class,
            'args' => $server(0),
            'ssh' => [['match' => 'chmod', 'exit_code' => 1, 'stderr' => 'read-only file system']],
            'outcome' => 'done',
        ],
        'skips a non-root server' => ['job' => CloseServerDataDirectoryJob::class, 'args' => $server(1), 'outcome' => 'done'],
        'skips a server that is not usable' => ['job' => CloseServerDataDirectoryJob::class, 'args' => $server(2), 'outcome' => 'done'],

        'stores the permissions of a GitHub App' => [
            'job' => GithubAppPermissionJob::class,
            'args' => $app,
            'http' => [
                ['match' => '/app/installations/99', 'body' => ['permissions' => ['deployments' => 'write'], 'account' => ['login' => 'acme']]],
                ['match' => '/app', 'body' => ['permissions' => $permissions, 'events' => ['push', 'pull_request']]],
            ],
            'outcome' => 'done',
            'check' => fn (array $result) => expect($result['rows']['github_apps']['changed'][7])->toHaveKeys(['contents', 'installation_account', 'webhook_events']),
        ],
        'reports an error of GitHub to the root team and tries again' => [
            'job' => GithubAppPermissionJob::class,
            'args' => $app,
            'http' => [['match' => '/app', 'status' => 401, 'headers' => $date, 'body' => ['message' => 'Bad credentials']]],
            'outcome' => 'retried',
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('GeneralNotification', 'Bad credentials'),
        ],
        'reports a wrong clock' => [
            'job' => GithubAppPermissionJob::class,
            'args' => $app,
            'http' => [['match' => '/app', 'status' => 401, 'headers' => ['Date' => now()->addHour()->toRfc7231String()], 'body' => ['message' => 'expired']]],
            'outcome' => 'retried',
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('Difference: 3600 seconds'),
        ],
        'reports a missing key' => [
            'job' => GithubAppPermissionJob::class,
            'args' => $app,
            'before' => fn () => DB::table('github_apps')->where('id', 7)->update(['private_key_id' => null]),
            'outcome' => 'retried',
        ],
    ],
];
