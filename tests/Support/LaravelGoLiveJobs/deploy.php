<?php

use App\Jobs\ApplicationDeploymentJob;
use App\Jobs\ConfigureDnsRecordJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\DnsProviderZone;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\IntegrationToken;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\SecretManagerLink;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Tests\Golden\Support\GoldenHarness;
use Tests\Support\LaravelGoDeployments;

/*
 * Deployments that the golden fixtures do not have: ends, retries, more servers, restarts, sources, and settings.
 * The test requires this file in its own scope, so nothing here can set a variable of the test.
 */
return (function (): array {
    $uuid = 'livedeployapp00000000001';
    $deployment = 'livedeployment0000000001';
    $commit = '0123456789abcdef0123456789abcdef01234567';
    $server = [
        ['match' => 'docker version --format', 'stdout' => '27.0.1'],
        ['match' => 'docker buildx version', 'stdout' => 'available'],
        ['match' => 'echo $HOME', 'stdout' => '/root'],
    ];
    $source = [
        ['match' => 'git ls-remote', 'stdout' => "$commit\trefs/heads/main"],
        ['match' => "cat /artifacts/$deployment/Dockerfile", 'stdout' => "FROM node:22-alpine\nWORKDIR /app\nCOPY . .\nRUN npm ci\nCMD [\"node\", \"server.js\"]"],
    ];
    $running = ['match' => "label=coolify.applicationUuid=$uuid", 'stdout' => json_encode(['ID' => '0a1b2c3d4e5f', 'Names' => "$uuid-20251231T120000", 'State' => 'running', 'Status' => 'Up 12 hours', 'Labels' => "coolify.applicationUuid=$uuid,coolify.pullRequestId=0"])];
    $image = ['match' => 'docker images -q', 'stdout' => 'f00dfeedcafe'];
    $registryLogin = ['match' => 'test -f /root/.docker/config.json', 'stdout' => 'OK'];

    $base = [
        'versions' => ['coolify' => '4.0.0-golden', 'helper' => '1.0.0-golden'],
        'server' => ['uuid' => 'liveserver00000000000001', 'name' => 'live-server', 'ip' => '10.0.0.1', 'user' => 'root'],
        'project' => ['uuid' => 'liveproject0000000000001', 'name' => 'Live Project', 'environment' => 'production'],
        'deployment' => ['uuid' => $deployment],
    ];
    $nginx = ['uuid' => $uuid, 'name' => 'live-nginx', 'build_pack' => 'dockerimage', 'docker_registry_image_name' => 'nginx', 'docker_registry_image_tag' => 'alpine', 'ports_exposes' => '80', 'domains' => 'https://live.example.com'];
    $node = ['uuid' => $uuid, 'name' => 'live-node', 'build_pack' => 'dockerfile', 'git_repository' => 'https://github.com/coollabsio/coolify-examples', 'git_branch' => 'main', 'base_directory' => '/', 'dockerfile_location' => '/Dockerfile', 'ports_exposes' => '3000', 'domains' => 'https://live.example.com'];

    $case = function (array $application, array $ssh = [], ?Closure $seed = null, array $more = []) use ($base, $server, $source): array {
        $fixture = ['application' => $application] + ($more['fixture'] ?? []) + $base;
        unset($more['fixture']);

        return $more + [
            'job' => ApplicationDeploymentJob::class,
            'args' => ['application_deployment_queue_id' => 1],
            'seed' => function () use ($fixture, $seed) {
                $id = GoldenHarness::seedDeployment($fixture);
                if ($seed) {
                    $seed(ApplicationDeploymentQueue::findOrFail($id), Application::firstOrFail());
                }
            },
            'before' => function () use ($more) {
                ApplicationDeploymentJob::$batch_counter = 0;
                config(['constants.coolify.version' => '4.0.0-golden']);
                ($more['change'] ?? fn () => null)();
            },
            'ssh' => [...$ssh, ...$server, ...$source, ...(isset($fixture['preview']) ? [['match' => 'docker image inspect', 'stdout' => 'null'], ['match' => 'found=inside', 'stdout' => 'inside', 'optional' => true]] : [])],
            'outcome' => 'done',
            'normalize' => LaravelGoDeployments::normalize(...),
        ];
    };
    $failed = ['outcome' => 'failed'];
    $finished = function (string $status, string ...$log): Closure {
        return function (array $result) use ($status, $log) {
            $row = $result['rows']['application_deployment_queues']['changed'];
            expect(end($row[array_key_first($row)]['status']))->toBe($status);
            if ($log) {
                expect(json_encode($result, JSON_UNESCAPED_SLASHES))->toContain(...$log);
            }
        };
    };
    $previous = function (array $change = []): Closure {
        return function (ApplicationDeploymentQueue $row, Application $application) use ($change) {
            // The last deployment stored the configuration that the application has now.
            $old = $row->replicate()->forceFill(['deployment_uuid' => 'livedeploymentold0000001', 'commit' => '0123456789abcdef0123456789abcdef01234567', 'status' => 'finished', 'finished_at' => now()]);
            $old->save();
            $application->markDeploymentConfigurationApplied($old);
            $application->forceFill($change)->save();
            $row->forceFill(['restart_only' => true])->save();
        };
    };
    $secondServer = function (array $change = [], array $pivot = []): Closure {
        return function (ApplicationDeploymentQueue $row, Application $application) use ($change) {
            $main = Server::firstOrFail();
            $other = (new Server)->forceFill($change + ['uuid' => 'liveserver00000000000002', 'name' => 'live-server-2', 'ip' => '10.0.0.2', 'user' => 'root', 'port' => 22, 'team_id' => $main->team_id, 'private_key_id' => $main->private_key_id]);
            $other->save();
            $other->settings->forceFill(['is_reachable' => true, 'is_usable' => true, 'ssh_host_key' => $main->settings->ssh_host_key])->saveQuietly();
            $destination = StandaloneDocker::where('server_id', $other->id)->firstOrFail();
            $application->additional_networks()->attach($destination->id, ['server_id' => $other->id]);
        };
    };
    $onSecondServer = function ($row, $application) use ($secondServer) {
        $secondServer()($row, $application);
        $other = Server::where('uuid', 'liveserver00000000000002')->first();
        $row->replicate()->forceFill(['deployment_uuid' => 'livedeploymentmain000001', 'status' => 'finished'])->save();
        $row->forceFill(['server_id' => $other->id, 'destination_id' => StandaloneDocker::where('server_id', $other->id)->value('id'), 'parent_deployment_uuid' => 'livedeploymentmain000001', 'commit' => '0123456789abcdef0123456789abcdef01234567'])->save();
    };
    $deleteWhen = fn (string $log): Closure => function () use ($log) {
        DB::unprepared("CREATE FUNCTION delete_now() RETURNS trigger AS $$ BEGIN DELETE FROM application_deployment_queues WHERE id = NEW.id; RETURN NULL; END $$ LANGUAGE plpgsql;
            CREATE TRIGGER delete_now AFTER UPDATE ON application_deployment_queues FOR EACH ROW WHEN (NEW.logs LIKE '%$log%') EXECUTE FUNCTION delete_now()");
    };
    $cancelWhen = fn (string $log): Closure => function () use ($log) {
        DB::unprepared("CREATE FUNCTION cancel_now() RETURNS trigger AS $$ BEGIN IF NEW.logs LIKE '%$log%' THEN NEW.status = 'cancelled-by-user'; END IF; RETURN NEW; END $$ LANGUAGE plpgsql;
            CREATE TRIGGER cancel_now BEFORE UPDATE ON application_deployment_queues FOR EACH ROW EXECUTE FUNCTION cancel_now()");
    };
    $git = fn (string $class, array $attributes): Closure => function (ApplicationDeploymentQueue $row, Application $application) use ($class, $attributes) {
        $team = Team::firstOrFail()->id;
        // GitHub Apps have an RSA key.
        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]), $pem);
        $key = PrivateKey::forceCreate(['uuid' => 'livekey00000000000000001', 'name' => 'live-key', 'private_key' => $pem, 'team_id' => $team, 'is_git_related' => true])->id;
        $app = $class::forceCreate($attributes + ['uuid' => 'livesource00000000000001', 'name' => 'live-source', 'team_id' => $team, 'private_key_id' => $key]);
        $application->forceFill(['source_id' => $app->id, 'source_type' => $class])->save();
    };

    $githubApp = ['api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'custom_user' => 'git', 'custom_port' => 22, 'app_id' => 12, 'installation_id' => 34, 'client_id' => 'c', 'client_secret' => 's', 'webhook_secret' => 'w', 'is_public' => false];
    $github = [
        ['match' => '/access_tokens', 'status' => 201, 'body' => ['token' => 'ghs_live', 'expires_at' => '2026-03-04T06:06:07Z']],
        ['match' => 'GET https://api.github.com/repos/', 'body' => ['id' => 77]],
    ];
    $preview = ['fixture' => [
        'deployment' => ['uuid' => $deployment, 'pull_request_id' => 7],
        'preview' => ['uuid' => 'livepreview0000000000001', 'pull_request_id' => 7, 'pull_request_html_url' => 'https://github.com/live/private/pull/7', 'is_fork_pull_request' => false],
    ]];
    $fork = array_replace_recursive($preview, ['fixture' => ['preview' => ['is_fork_pull_request' => true]]]);
    $checkedOut = [['match' => 'rev-parse HEAD', 'stdout' => $commit], ['match' => 'git log -1', 'stdout' => "Fix the build\n\nMore text"]];
    $pullRequest = fn (string $type, Closure $source): Closure => function (ApplicationDeploymentQueue $row, Application $application) use ($type, $source) {
        $source($row, $application);
        $row->forceFill(['git_type' => $type])->save();
    };

    $swarm = fn (array $columns = [], array $settings = []): Closure => function (ApplicationDeploymentQueue $row, Application $application) use ($columns, $settings) {
        Server::firstOrFail()->settings->forceFill(['is_swarm_manager' => true])->saveQuietly();
        $swarm = SwarmDocker::forceCreate(['id' => 9, 'uuid' => 'liveswarm000000000000001', 'name' => 'swarm', 'network' => 'coolify-overlay', 'server_id' => Server::firstOrFail()->id]);
        $application->forceFill(['destination_id' => $swarm->id, 'destination_type' => SwarmDocker::class, ...$columns])->save();
        $application->settings->forceFill($settings)->save();
        $row->forceFill(['destination_id' => $swarm->id])->save();
    };
    $unreachable = fn () => Server::firstOrFail()->settings->forceFill(['is_reachable' => false])->saveQuietly();
    $compose = "services:\n  app:\n    image: alpine\n    command: sleep infinity\n";
    $doppler = function (ApplicationDeploymentQueue $row, Application $application) {
        $token = IntegrationToken::forceCreate(['uuid' => 'livetoken000000000000001', 'team_id' => Team::firstOrFail()->id, 'provider' => 'doppler', 'name' => 'Doppler', 'token' => 'dp.st.token', 'capabilities' => ['secrets']]);
        SecretManagerLink::forceCreate(['uuid' => 'livelink0000000000000001', 'name' => 'default', 'integration_token_id' => $token->id, 'resourceable_type' => Application::class, 'resourceable_id' => $application->id, 'settings' => []]);
    };

    // A push deployment on a build server, in a team where a member can change only this project. The last deployment there had the same settings.
    $onBuildServer = function (ApplicationDeploymentQueue $row, Application $application) use ($previous) {
        $main = Server::firstOrFail();
        $builder = (new Server)->forceFill(['uuid' => 'livebuilder0000000000001', 'name' => 'live-builder', 'ip' => '10.0.0.2', 'user' => 'root', 'port' => 22, 'team_id' => $main->team_id, 'private_key_id' => $main->private_key_id]);
        $builder->save();
        $builder->settings->forceFill(['is_reachable' => true, 'is_usable' => true, 'server_role' => 'build', 'ssh_host_key' => $main->settings->ssh_host_key])->saveQuietly();
        $application->settings->forceFill(['is_build_server_enabled' => true])->save();
        User::factory()->create()->teams()->attach($main->team_id, ['role' => 'member', 'access' => json_encode([['scope' => 'project', 'uuid' => 'liveproject0000000000001', 'levels' => ['write']]])]);
        $previous()($row->forceFill(['is_webhook' => true, 'build_server_id' => $builder->id]), $application);
        $row->forceFill(['restart_only' => false])->save();
        // An intended difference: Go also stores a hash of the preview variables that reach the build. There are none.
        $old = ApplicationDeploymentQueue::where('status', 'finished')->sole();
        $old->update(['configuration_snapshot' => ['preview_build_hash' => hash_hmac('sha256', '[]', config('app.key'))] + $old->configuration_snapshot]);
    };
    // The deployment of a user stores the settings that the application had then. The last deployment had other ones.
    $queuedByUser = function (ApplicationDeploymentQueue $row, Application $application) use ($onBuildServer) {
        $onBuildServer($row, $application);
        $application->forceFill(['install_command' => 'npm ci'])->save();
        $row->forceFill(['is_webhook' => false])->save();
        $row->update(['configuration_snapshot' => ['preview_build_hash' => hash_hmac('sha256', '[]', config('app.key'))] + $application->refresh()->deploymentConfigurationSnapshot()]);
    };
    $pushed = ['docker_registry_image_name' => 'registry.example.com/live/app'] + $node;

    return ['seed' => fn () => null, 'cases' => [
        // Ends.
        'does nothing for a cancelled deployment' => $case($nginx, seed: fn ($row) => $row->forceFill(['status' => 'cancelled-by-user'])->save()),
        'does nothing for a failed deployment' => $case($nginx, seed: fn ($row) => $row->forceFill(['status' => 'failed'])->save()),
        'stops when a user cancels during the build' => $case($node, more: ['change' => $cancelWhen('Building docker image started'), 'check' => $finished('cancelled-by-user')] + $failed),
        // The user deletes the application, and its deployments go with it.
        'ends when the deployment is deleted during the build' => $case($node, more: ['change' => $deleteWhen('Building docker image started')] + $failed),
        'stops when a user cancels during the rolling update' => $case($nginx, [$running], more: ['change' => $cancelWhen('Rolling update started'), 'check' => $finished('cancelled-by-user')] + $failed),
        'stops on a server that is not usable' => $case($nginx, seed: fn () => Server::first()->settings->forceFill(['force_disabled' => true])->saveQuietly(), more: $failed),
        'fails when the build fails' => $case($node, [['match' => 'bash /artifacts/build.sh', 'stderr' => 'npm error', 'exit_code' => 1]], more: ['check' => $finished('failed', 'npm error')] + $failed),
        'fails when the repository cannot be read' => $case($node, [['match' => 'git ls-remote', 'stderr' => 'fatal: repository not found', 'exit_code' => 128]], more: ['check' => $finished('failed')] + $failed),
        'fails when the new container does not start' => $case($nginx, [['match' => 'up --build -d', 'stderr' => 'port is already allocated', 'exit_code' => 1], $running], more: ['check' => $finished('failed')] + $failed),
        'fails when the SSH connection closes in the build' => $case($node, [['match' => 'bash /artifacts/build.sh', 'stderr' => 'Connection closed', 'exit_code' => 255]], more: $failed),
        'connects again when SSH refuses a connection' => $case($nginx, [['match' => 'docker run -d', 'sequence' => [['stderr' => 'ssh: connect to host 10.0.0.1 port 22: Connection refused', 'exit_code' => 255], ['stdout' => 'pulled']]]], more: ['check' => $finished('finished', 'SSH connection failed. Retrying')]),
        'tells the team about a failed deployment' => $case($node, [['match' => 'bash /artifacts/build.sh', 'stderr' => 'npm error', 'exit_code' => 1]], fn () => Team::first()->emailNotificationSettings->forceFill(['use_instance_email_settings' => true, 'deployment_failure_email_notifications' => true])->save(), $failed),

        // The next deployment of the queue.
        'starts the next deployment' => $case($nginx, seed: fn ($row) => $row->replicate()->forceFill(['deployment_uuid' => 'livedeployment0000000002'])->save()),
        'starts the next deployment after a failure' => $case($node, [['match' => 'bash /artifacts/build.sh', 'exit_code' => 1]], fn ($row) => $row->replicate()->forceFill(['deployment_uuid' => 'livedeployment0000000002'])->save(), $failed),

        // More servers.
        'deploys to a second server' => $case($node + ['docker_registry_image_name' => 'registry.example.com/live/app'], [$registryLogin], $secondServer(), ['cache' => ["multi-server-deployment-queued:$deployment"], 'check' => fn (array $result) => expect(array_column($result['queued'], 'class'))->toContain(ApplicationDeploymentJob::class)
            ->and(array_values($result['cache'])[0][0])->toBeTrue()]),
        'needs a registry image for a second server' => $case($node, seed: $secondServer(), more: ['check' => $finished('failed', 'multiple servers')] + $failed),
        'warns about volumes on more than one server' => $case($nginx, seed: function ($row, $application) use ($secondServer) {
            $secondServer()($row, $application);
            LocalPersistentVolume::forceCreate(['uuid' => 'livevolume00000000000001', 'name' => 'live-data', 'mount_path' => '/data', 'resource_id' => $application->id, 'resource_type' => Application::class]);
        }),
        'deploys on the second server' => $case($node + ['docker_registry_image_name' => 'registry.example.com/live/app'], [$image, $registryLogin], $onSecondServer),
        'tells the team when the last server is done' => $case($node + ['docker_registry_image_name' => 'registry.example.com/live/app'], [$image, $registryLogin], function ($row, $application) use ($onSecondServer) {
            $onSecondServer($row, $application);
            Team::first()->emailNotificationSettings->forceFill(['use_instance_email_settings' => true, 'deployment_success_email_notifications' => true])->save();
        }, ['change' => fn () => Cache::put('multi-server-deployment-queued:livedeploymentmain000001', true, now()->addDay()), 'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('Notification')]),
        'fails on the second server without the image' => $case($node + ['docker_registry_image_name' => 'registry.example.com/live/app'], [$registryLogin], $onSecondServer, $failed),

        // Restarts, rollbacks, and images that exist.
        'restarts with the image' => $case(['build_pack' => 'nixpacks'] + $node, [$image, $running], $previous()),
        'restarts a static app without its image' => $case(['build_pack' => 'static', 'publish_directory' => '/', 'static_image' => 'nginx:alpine'] + $node, seed: $previous()),
        'skips the build of the same commit' => $case($node, [$image, $running], function ($row, $application) use ($previous) {
            $previous()($row, $application);
            $row->forceFill(['restart_only' => false])->save();
        }),
        'builds again after a change of the build' => $case($node, [$image, $running], function ($row, $application) use ($previous) {
            $previous(['dockerfile_target_build' => 'release'])($row, $application);
            $row->forceFill(['restart_only' => false])->save();
        }),
        'rolls back to a commit' => $case($node, [$image, $running], fn ($row) => $row->forceFill(['rollback' => true, 'commit' => 'fedcba9876543210fedcba9876543210fedcba98'])->save()),
        'builds without the cache' => $case($node, seed: fn ($row) => $row->forceFill(['force_rebuild' => true])->save()),

        // Containers.
        'replaces a healthy container' => $case($nginx + ['health_check_enabled' => true, 'health_check_path' => '/health', 'health_check_start_period' => 1], [['match' => 'State.Health.Status', 'stdout' => '"healthy"'], $running]),
        'waits for a container that starts slowly' => $case($nginx + ['health_check_enabled' => true, 'health_check_interval' => 1, 'health_check_retries' => 3, 'health_check_start_period' => 0], [['match' => 'State.Health.Status', 'sequence' => [['stdout' => '"starting"'], ['stdout' => '"healthy"']]], $running]),
        'runs the commands before and after' => $case($node + ['pre_deployment_command' => "php artisan migrate --force\necho 'it\\'s done'", 'post_deployment_command' => 'php artisan optimize'], [$running]),
        'finishes when the post-deployment command fails' => $case($node + ['post_deployment_command' => 'exit 3'], [['match' => 'exit 3', 'stderr' => 'no', 'exit_code' => 3], $running]),
        'uses a fixed container name' => $case($nginx + ['settings' => ['is_consistent_container_name_enabled' => true]], [$running]),
        'uses a custom container name' => $case($nginx + ['settings' => ['custom_internal_name' => 'my-app']], [$running]),
        'starts replicas' => $case($nginx + ['replicas' => 3], [$running]),
        'maps volumes and files' => $case($nginx + ['file_storages' => [['uuid' => 'livefile0000000000000001', 'fs_path' => "/data/coolify/applications/$uuid/app.conf", 'mount_path' => '/etc/app.conf', 'content' => "listen 80;\n", 'is_directory' => false]]], [['match' => 'app.conf', 'stdout' => '1:missing']], fn ($row, $application) => LocalPersistentVolume::forceCreate(['uuid' => 'livevolume00000000000001', 'name' => 'live-data', 'mount_path' => '/data', 'resource_id' => $application->id, 'resource_type' => Application::class])),
        'sets limits and Docker options' => $case($nginx + ['ports_mappings' => '8080:80,53:53/udp', 'limits_memory' => '512m', 'limits_cpus' => '1.5', 'limits_cpuset' => '0,1', 'custom_docker_run_options' => '--cap-add=NET_ADMIN --ulimit nofile=1024:2048 --hostname live --shm-size=1g --add-host a.example.com:10.0.0.9']),
        'protects the app with a password' => $case($nginx + ['is_http_basic_auth_enabled' => true, 'http_basic_auth_username' => 'user', 'http_basic_auth_password' => 'secret-password', 'redirect' => 'www'], more: ['normalize' => function (array $result): array {
            // bcrypt salts are random, and the Compose file with the labels is encoded.
            // An intended difference: Go does not store the password in the history of the configuration.
            array_walk_recursive($result, function (mixed &$value, int|string $key): void {
                if ($key === 'display_value' && $value === 'secret-password') {
                    $value = 'Hidden';
                }
                if (is_string($value)) {
                    $value = preg_replace_callback('/[A-Za-z0-9+\/]{80,}={0,2}/', fn (array $match): string => str_contains($text = (string) base64_decode($match[0]), '$2y$') ? $text : $match[0], $value);
                    $value = preg_replace('/\$+2y\$+\d+\$+[.\/A-Za-z0-9]{53}/', '<hash>', $value);
                }
            });

            return LaravelGoDeployments::normalize($result);
        }]),
        'deploys to a server without a proxy' => $case($nginx, more: ['fixture' => ['server' => ['proxy' => 'NONE'] + $base['server']]]),
        'deploys behind Caddy' => $case($nginx + ['redirect' => 'non-www'], [$running], more: ['fixture' => ['server' => ['proxy' => 'CADDY'] + $base['server']]]),

        // Builds.
        'pushes the image to a registry' => $case($node + ['docker_registry_image_name' => 'registry.example.com/live/app', 'docker_registry_image_tag' => 'stable'], [$registryLogin]),
        'fails when the push fails' => $case($node + ['docker_registry_image_name' => 'registry.example.com/live/app'], [$registryLogin, ['match' => 'docker push', 'stderr' => 'denied', 'exit_code' => 1]], more: $failed),
        'builds an inline Dockerfile' => $case(['dockerfile' => "FROM nginx:alpine\nARG VERSION\nRUN echo hi\n", 'git_repository' => 'coollabsio/coolify', 'git_branch' => 'main', 'environment_variables' => [['key' => 'VERSION', 'value' => '1.2', 'is_buildtime' => true]]] + $node, [['match' => "cat /artifacts/$deployment/Dockerfile", 'stdout' => "FROM nginx:alpine\nARG VERSION\nRUN echo hi"]]),
        'builds with secrets' => $case($node + ['settings' => ['use_build_secrets' => true], 'environment_variables' => [
            ['key' => 'TOKEN', 'value' => 'se"cret $x', 'is_buildtime' => true, 'is_runtime' => false],
            ['key' => 'MULTI', 'value' => "a\nb", 'is_multiline' => true, 'is_buildtime' => true],
            ['key' => 'LITERAL', 'value' => '$HOME', 'is_literal' => true],
        ]]),
        'keeps the repository' => $case($node + ['settings' => ['is_preserve_repository_enabled' => true, 'is_git_submodules_enabled' => true, 'is_git_lfs_enabled' => true]]),
        'builds in a subdirectory with a watch path' => $case(['base_directory' => '/apps/web'] + $node + ['watch_paths' => 'apps/web/**'], [['match' => 'echo inside', 'stdout' => 'inside'], ['match' => "cat /artifacts/$deployment/apps/web/Dockerfile", 'stdout' => "FROM scratch\nCOPY . ."]]),

        // Sources.
        'clones with a deploy key' => $case(['git_repository' => 'git@github.com:live/private.git'] + $node, seed: fn ($row, $application) => $application->forceFill(['private_key_id' => PrivateKey::firstOrFail()->id])->save()),
        'clones with a deploy key on another port' => $case(['git_repository' => 'ssh://git@git.example.com:2222/live/private.git'] + $node, seed: fn ($row, $application) => $application->forceFill(['private_key_id' => PrivateKey::firstOrFail()->id])->save()),
        'clones with a GitHub App' => $case(['git_repository' => 'live/private'] + $node, seed: $git(GithubApp::class, $githubApp), more: ['http' => $github]),
        'clones a public GitHub repository of a source' => $case(['git_repository' => 'coollabsio/coolify-examples'] + $node, seed: $git(GithubApp::class, ['api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'is_public' => true])),
        'clones from GitLab with a deploy key' => $case(['git_repository' => 'git@gitlab.com:live/private.git'] + $node, seed: $git(GitlabApp::class, ['api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com', 'custom_user' => 'git', 'custom_port' => 22, 'is_public' => false])),
        'clones from GitLab with a token' => $case(['git_repository' => 'live/private'] + $node, seed: $git(GitlabApp::class, ['api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com', 'is_public' => false, 'access_token' => 'glpat-live', 'refresh_token' => 'refresh', 'expires_at' => 1893456000])),
        'deploys a pull request with a GitHub App' => $case(['git_repository' => 'live/private'] + $node, seed: $pullRequest('github', $git(GithubApp::class, $githubApp)), more: ['http' => $github] + $preview),
        'adds the DNS record of a pull request' => $case(['git_repository' => 'live/private'] + $node, seed: function (ApplicationDeploymentQueue $row, Application $application) use ($pullRequest, $git, $githubApp): void {
            $pullRequest('github', $git(GithubApp::class, $githubApp))($row, $application);
            $token = IntegrationToken::forceCreate(['uuid' => 'livednstoken000000000001', 'team_id' => Team::firstOrFail()->id, 'provider' => 'cloudflare', 'name' => 'Cloudflare', 'token' => 'secret', 'capabilities' => ['dns'], 'metadata' => ['automatic_dns' => true]]);
            DnsProviderZone::forceCreate(['uuid' => 'livednszone0000000000001', 'integration_token_id' => $token->id, 'provider_zone_id' => 'cf-zone', 'name' => 'example.com']);
            Server::firstOrFail()->settings->forceFill(['public_ipv4' => '203.0.113.10'])->saveQuietly();
            ApplicationPreview::firstOrFail()->forceFill(['fqdn' => 'https://7.live.example.com'])->saveQuietly();
        }, more: ['http' => $github, 'check' => fn (array $result) => expect(array_column($result['queued'], 'class'))->toContain(ConfigureDnsRecordJob::class)] + $preview),
        'fails a pull request with a GitHub App' => $case(['git_repository' => 'live/private'] + $node, [['match' => 'bash /artifacts/build.sh', 'stderr' => 'npm error', 'exit_code' => 1]], $pullRequest('github', $git(GithubApp::class, $githubApp)), ['http' => $github] + $preview + $failed),
        'deploys a merge request of GitLab' => $case(['git_repository' => 'live/private'] + $node, seed: $pullRequest('gitlab', $git(GitlabApp::class, ['api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com', 'is_public' => false, 'access_token' => 'glpat-live', 'refresh_token' => 'refresh', 'expires_at' => 1893456000])), more: $preview),
        'deploys a pull request with a deploy key' => $case(['git_repository' => 'git@git.example.com:live/private.git'] + $node, seed: $pullRequest('gitea', fn ($row, $application) => $application->forceFill(['private_key_id' => PrivateKey::firstOrFail()->id])->save()), more: $preview),
        'waits for the approval of a fork' => $case(['git_repository' => 'live/private'] + $node, $checkedOut, $pullRequest('github', $git(GithubApp::class, $githubApp)), ['http' => $github, 'check' => $finished('cancelled-by-user', 'must approve')] + $fork),
        'deploys an approved commit of a fork' => $case($node, $checkedOut, function ($row) use ($commit) {
            $row->forceFill(['git_type' => 'github'])->save();
            ApplicationPreview::firstOrFail()->forceFill(['approved_commit' => $commit])->save();
        }, ['check' => $finished('finished', 'An admin approved commit')] + $fork),
        'restarts a pull request' => $case($node, [$image], fn ($row) => $row->forceFill(['restart_only' => true, 'git_type' => 'github'])->save(), $preview),

        // Secrets of a secret manager.
        'reads the secrets of Doppler' => $case(['environment_variables' => [['key' => 'TOKEN', 'value' => '{{vault.TOKEN}}', 'is_buildtime' => true], ['key' => 'URL', 'value' => 'https://{{vault.HOST}}/x']]] + $node, seed: $doppler, more: [
            'http' => [['match' => 'GET https://api.doppler.com/v3/configs/config/secrets/download', 'body' => ['TOKEN' => 'doppler-secret-value', 'HOST' => 'secret.example.com']]],
            'check' => function (array $result) use ($finished) {
                $finished('finished', 'Fetched 2 secrets')($result);
                expect(json_encode($result['rows']))->not->toContain('doppler-secret-value');
            },
        ]),
        'stops when the secrets cannot be read' => $case(['environment_variables' => [['key' => 'TOKEN', 'value' => '{{vault.TOKEN}}']]] + $node, seed: $doppler, more: ['http' => [['match' => 'api.doppler.com', 'status' => 401, 'body' => ['messages' => ['Invalid token']]]], 'check' => $finished('failed', 'Could not fetch secrets')] + $failed),
        'stops without a secret manager' => $case(['environment_variables' => [['key' => 'TOKEN', 'value' => '{{vault.TOKEN}}']]] + $node, more: ['check' => $finished('failed', 'no secret manager source')] + $failed),

        // The PHP worker cannot do these in the test.
        'stops after the timeout of the server' => $case($node, [['match' => 'bash /artifacts/build.sh', 'delay_ms' => 6000]], fn () => Server::firstOrFail()->settings->forceFill(['dynamic_timeout' => 3])->saveQuietly(), ['runtimes' => ['go'], 'check' => function (array $result) use ($finished) {
            $finished('failed', 'Deployment failed: Timeout of 3 seconds exceeded.', 'CleanupHelperContainersJob')($result);
        }] + $failed),
        // An intended difference: PHP builds with any settings. Go checks them again, because they can change while a deployment waits.
        'refuses build settings that changed in the queue' => $case($pushed, [$registryLogin], $onBuildServer, ['runtimes' => ['go'], 'change' => fn () => Application::firstOrFail()->update(['custom_docker_build_options' => '--no-cache']), 'check' => function (array $result) use ($finished) {
            $finished('failed', 'must deploy it once')($result);
            expect(json_encode($result['outside'], JSON_UNESCAPED_SLASHES))->not->toContain('git clone');
        }] + $failed),
        'refuses build settings that changed after a user queued the deployment' => $case($pushed, [$registryLogin], $queuedByUser, ['runtimes' => ['go'], 'change' => fn () => Application::firstOrFail()->update(['custom_docker_build_options' => '--no-cache']), 'check' => function (array $result) use ($finished) {
            $finished('failed', 'must deploy it again')($result);
            expect(json_encode($result['outside'], JSON_UNESCAPED_SLASHES))->not->toContain('git clone');
        }] + $failed),
        'builds the settings that a user queued' => $case($pushed, [$registryLogin], $queuedByUser, ['runtimes' => ['go'], 'change' => fn () => Application::firstOrFail()->update(['health_check_path' => '/up']), 'check' => $finished('finished')]),
        'releases the build server when the deployment server builds' => $case($pushed, [$registryLogin], $onBuildServer, ['runtimes' => ['go'], 'change' => fn () => Server::where('uuid', 'livebuilder0000000000001')->sole()->settings->forceFill(['is_usable' => false])->saveQuietly(), 'check' => function (array $result) use ($finished) {
            $finished('finished', 'Using the deployment server.')($result);
            expect(ApplicationDeploymentQueue::findOrFail(1)->build_server_id)->toBeNull();
        }]),
        'stores the build settings of the start when they change during the build' => $case($pushed, [$registryLogin], $onBuildServer, ['runtimes' => ['go'], 'change' => function () {
            DB::unprepared("CREATE FUNCTION change_now() RETURNS trigger AS $$ BEGIN UPDATE applications SET custom_docker_build_options = '--no-cache'; RETURN NULL; END $$ LANGUAGE plpgsql;
                CREATE TRIGGER change_now AFTER UPDATE ON application_deployment_queues FOR EACH ROW WHEN (NEW.logs LIKE '%Building docker image started%') EXECUTE FUNCTION change_now()");
        }, 'check' => function (array $result) use ($finished) {
            $finished('finished')($result);
            $deployment = ApplicationDeploymentQueue::findOrFail(1);
            expect(Application::firstOrFail()->custom_docker_build_options)->toBe('--no-cache')
                ->and(collect($deployment->configuration_snapshot['sections']['build']['items'])->firstWhere('key', 'custom_docker_build_options')['compare_value'])->toBeNull();
        }]),
        'deploys an image to a swarm' => $case($nginx, seed: $swarm(), more: ['check' => $finished('finished', 'docker stack deploy', 'node.role == worker')]),
        'deploys to a swarm with constraints and limits' => $case(['limits_memory' => '512m', 'limits_cpus' => '1.5', 'limits_cpuset' => '0,1', 'ports_mappings' => '8080:80'] + $nginx, seed: $swarm([
            'swarm_replicas' => 3, 'swarm_placement_constraints' => base64_encode("placement:\n  constraints:\n    - node.labels.zone == a\n  max_replicas_per_node: 2\nupdate_config:\n  parallelism: 2\nreplicas: 5\n"),
        ]), more: ['check' => $finished('finished', 'node.labels.zone == a')]),
        'deploys to every node of a swarm with a GPU' => $case($nginx, seed: $swarm([], ['is_swarm_only_worker_nodes' => false, 'is_gpu_enabled' => true, 'gpu_count' => '1'])),
        'builds a Dockerfile for a swarm' => $case($node, seed: $swarm()),
        'deploys a pull request to a swarm' => $case($node, $checkedOut, $pullRequest('github', $git(GithubApp::class, $githubApp + ['uuid' => 'x'])), ['change' => fn () => $swarm(['swarm_replicas' => 3])(ApplicationDeploymentQueue::firstOrFail(), Application::firstOrFail()), 'http' => $github] + $preview),
        'deploys a Compose application to a swarm' => $case(['build_pack' => 'dockercompose', 'docker_compose_location' => '/docker-compose.yaml', 'domains' => null] + $node, [['match' => '__COOLIFY_COMPOSE_SYMLINK__', 'stdout' => $compose]], $swarm()),
        'reports a stack that does not start' => $case($nginx, [['match' => 'docker stack deploy', 'exit_code' => 1, 'stderr' => 'this node is not a swarm manager']], $swarm(), ['check' => $finished('failed', 'Rolling update failed')] + $failed),
        'stops when the server is still unreachable' => $case($nginx, [['match' => 'owner.json', 'exit_code' => 255, 'stderr' => 'ssh: connect to host 10.0.0.1 port 22: Connection refused']], $unreachable, ['check' => $finished('failed', 'Server is not functional.')] + $failed),
        'stops on an unreachable server that is disabled' => $case($nginx, seed: fn () => Server::firstOrFail()->settings->forceFill(['is_reachable' => false, 'force_disabled' => true])->saveQuietly(), more: ['check' => $finished('failed', 'Server is not functional.')] + $failed),
        'deploys to a server that answers again' => $case($nginx, [['match' => 'docker version --format json', 'stdout' => '{"Server":{"Version":"27.0.1"}}'], ['match' => 'docker compose version', 'stdout' => 'v2.35.1']], $unreachable, ['check' => $finished('finished')]),
    ]];
})();
