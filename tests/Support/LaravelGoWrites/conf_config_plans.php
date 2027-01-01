<?php

use App\Models\Application;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentConfigRevision;
use App\Models\GithubApp;
use App\Models\IntegrationToken;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\ScheduledVolumeBackup;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\StandaloneSqlite;
use App\Services\ProjectConfig\ConfigExporter;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

$compose = "services:\n  web:\n    image: nginx\n    volumes:\n      - data:/data\n      - outside:/outside\n  worker:\n    image: busybox\nvolumes:\n  data:\n  outside:\n    external: true\n  share:\n    driver_opts:\n      type: nfs\n";

$file = fn (array $resources, array $more = [], array $environment = []): string => json_encode($more + [
    'version' => 1, 'resources' => (object) $resources, 'environments' => ['production' => $environment + ['branch' => 'main']],
], JSON_UNESCAPED_SLASHES | JSON_PRESERVE_ZERO_FRACTION);

return [
    'fixtures' => function (object $f) use ($file, $compose): void {
        $key = fn (Model $model, string $key) => $model->forceFill(['config_key' => $key])->saveQuietly();
        $f->sqlite = StandaloneSqlite::forceCreate($f->location + ['uuid' => 'store-sqlite', 'name' => 'lite', 'image' => 'peakimages/sqlite:3.55.0-v0.4.0']);
        $f->redis = Fixtures::database($f, 'redis');
        $f->web = Application::factory()->create($f->location + ['uuid' => 'store-web', 'name' => 'web', 'build_pack' => 'dockerimage', 'docker_registry_image_name' => 'nginx', 'docker_registry_image_tag' => '1',
            'fqdn' => 'https://web.example.com', 'ports_exposes' => '80', 'git_repository' => 'coollabsio/coolify', 'custom_docker_run_options' => null]);
        $f->web->settings->update(['is_debug_enabled' => true]);
        $f->stack = Application::factory()->create($f->location + ['uuid' => 'store-stack', 'name' => 'stack', 'build_pack' => 'dockercompose', 'docker_compose_raw' => $compose, 'fqdn' => null]);
        $f->pack = Service::factory()->create($f->location + ['uuid' => 'store-pack', 'name' => 'pack', 'server_id' => $f->server->id, 'docker_compose_raw' => $compose, 'service_type' => null]);
        $f->part = ServiceApplication::create(['uuid' => 'store-part', 'service_id' => $f->pack->id, 'name' => 'web', 'image' => 'nginx', 'fqdn' => 'https://pack.example.com', 'is_gzip_enabled' => false]);
        $f->pack->forceFill(['config_meta' => ['managed_domains' => ['web']]])->saveQuietly();
        $f->second = Server::factory()->create(['uuid' => 'store-second-server', 'team_id' => $f->team->id, 'name' => 'second']);
        $f->second->standaloneDockers()->forceCreate(['uuid' => 'store-second-a', 'name' => 'a', 'network' => 'a', 'server_id' => $f->second->id]);
        foreach (['twin', 'twin'] as $index => $name) {
            Server::factory()->create(['uuid' => "store-twin-$index", 'team_id' => $f->team->id, 'name' => $name]);
        }
        $away = Server::factory()->create(['uuid' => 'store-away', 'team_id' => $f->team->id, 'name' => 'away']);
        $away->forceFill(['server_metadata' => ['transfer' => ['status' => 'transferred']]])->save();
        $empty = Server::factory()->create(['uuid' => 'store-empty', 'team_id' => $f->team->id, 'name' => 'empty']);
        $empty->standaloneDockers()->delete();
        $s3 = fn (string $name, bool $usable = true): S3Storage => S3Storage::forceCreate(['uuid' => "s3-$name", 'team_id' => $f->team->id, 'name' => $name, 'key' => 'k', 'secret' => 's', 'bucket' => 'b', 'region' => 'r', 'endpoint' => 'https://s3.example.com', 'is_usable' => $usable]);
        $archive = $s3('archive');
        $s3('broken', false);
        foreach (['doppler' => 'dp.sa.x', 'infisical' => 'x', 'vault' => 'x'] as $provider => $token) {
            IntegrationToken::forceCreate(['uuid' => "token-$provider", 'team_id' => $f->team->id, 'name' => $provider, 'provider' => $provider, 'token' => $token, 'capabilities' => ['secrets']]);
        }
        foreach ([0, 1] as $index) {
            PrivateKey::withoutEvents(fn () => PrivateKey::forceCreate(['uuid' => "key-$index", 'team_id' => $f->team->id, 'name' => 'same key', 'private_key' => 'unused', 'fingerprint' => "unused-$index"]));
        }
        foreach ([$f, $f->other] as $side) {
            GithubApp::forceCreate(['uuid' => "$side->name-github", 'team_id' => $side->team->id, 'name' => 'github', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'is_system_wide' => true]);
        }

        foreach ([['PLAIN', 'secret', null], ['VALUE', 'kept', ['form' => 'value']], ['NEEDED', '', ['form' => 'required']], ['FILLED', 'x', ['form' => 'required']], ['MADE', 'x', ['form' => 'generate', 'generate' => 'password', 'length' => 64, 'rotation' => 1]]] as [$name, $value, $meta]) {
            $variable = $f->web->environment_variables()->create(['key' => $name, 'value' => $value]);
            $variable->forceFill(['config_meta' => $meta])->saveQuietly();
        }
        foreach (['store-web-data' => '/data', 'logs' => '/logs'] as $name => $mount) {
            $volume = LocalPersistentVolume::create(['name' => $name, 'mount_path' => $mount, 'resource_id' => $f->web->id, 'resource_type' => $f->web->getMorphClass()]);
        }
        ScheduledVolumeBackup::create(['team_id' => $f->team->id, 'backupable_id' => $volume->id, 'backupable_type' => $volume->getMorphClass(), 'frequency' => 'daily', 's3_storage_id' => $archive->id, 'save_s3' => true, 'retention_max_storage_s3' => 2.5]);
        DB::table('local_file_volumes')->insert(['uuid' => 'store-file', 'fs_path' => '/x', 'fs_path_hash' => hash('sha256', '/x'), 'mount_path' => '/etc/app.conf', 'content' => encrypt('a', false), 'resource_id' => $f->web->id, 'resource_type' => $f->web->getMorphClass()]);
        $f->web->scheduled_tasks()->create(['name' => 'clean', 'command' => 'clean', 'frequency' => 'daily', 'team_id' => $f->team->id]);
        $f->web->tags()->attach($f->tag->id);
        $f->web->secretManagerLinks()->create(['name' => 'default', 'integration_token_id' => IntegrationToken::query()->where('name', 'vault')->value('id'), 'settings' => ['mount' => 'kv', 'path' => 'app']]);
        $f->database->scheduledBackups()->forceCreate(['uuid' => 'store-backup', 'frequency' => 'daily', 'team_id' => $f->team->id, 'save_s3' => false, 'database_id' => $f->database->id, 'database_type' => $f->database->getMorphClass()]);
        $key($f->web, 'web');
        $key($f->stack, 'stack');
        $key($f->pack, 'pack');
        $key($f->database, 'db');
        $key($f->redis, 'cache');

        $f->link = EnvironmentConfigLink::forceCreate(['uuid' => 'store-link', 'environment_id' => $f->environment->id, 'mode' => 'api', 'read_server_id' => $f->server->id, 'destination_type' => $f->destination->getMorphClass(), 'destination_id' => $f->destination->id, 'auto_apply' => true, 'suspended_at' => now()]);
        $f->gitProject = $f->project->environments()->create(['name' => 'staging']);
        $f->gitProject->forceFill(['uuid' => 'store-staging'])->save();
        $git = EnvironmentConfigLink::forceCreate(['uuid' => 'store-git', 'environment_id' => $f->gitProject->id, 'mode' => 'git', 'repository' => 'acme/shop', 'branch' => 'main', 'file_path' => 'coolify.json', 'webhook_secret' => 'secret', 'read_server_id' => $f->server->id, 'auto_apply' => false]);
        $elsewhere = $f->elsewhere->environments()->sole();
        $elsewhere->forceFill(['uuid' => 'store-unlinked'])->save();
        $empty = EnvironmentConfigLink::forceCreate(['uuid' => 'store-empty-link', 'environment_id' => $f->elsewhere->environments()->create(['name' => 'empty'])->id, 'mode' => 'api']);
        $revision = fn (EnvironmentConfigLink $link, string $uuid, ?string $raw, array $attributes = []) => EnvironmentConfigRevision::forceCreate($attributes + [
            'uuid' => $uuid, 'link_id' => $link->id, 'trigger' => 'push', 'commit_sha' => str_repeat('a', 40), 'status' => 'applied', 'file_contents' => $raw,
        ]);
        $broken = EnvironmentConfigLink::forceCreate(['uuid' => 'store-broken-link', 'environment_id' => $f->elsewhere->environments()->create(['name' => 'broken'])->id, 'mode' => 'api', 'suspended_at' => now()]);
        $revision($broken, 'store-broken-file', '{', ['status' => 'failed']);
        $f->exported = json_encode(app(ConfigExporter::class)->export($f->environment->fresh()));
        $held = [['application_uuid' => 'store-web', 'commit_sha' => str_repeat('b', 40)]];
        $revision($f->link, 'store-exported', $f->exported);
        $revision($f->link, 'store-without-file', null);
        $revision($f->link, 'store-broken', '{', ['held_deployments' => $held]);
        $revision($git, 'store-safe', $file(['new' => ['type' => 'redis']]), ['held_deployments' => $held]);
        $revision($git, 'store-nothing', $file([]));
        $revision($f->link, 'store-old-waiting', $f->exported, ['status' => 'waiting_approval', 'held_deployments' => $held, 'commit_sha' => str_repeat('d', 40)]);
    },

    'run' => function (object $f, Calls $call) use ($file): void {
        $plan = fn (mixed $file, ?int $status = 200, string $role = 'root', string $uuid = 'store-environment') => $call('POST', "/api/v1/environments/$uuid/config/plan", ['file' => $file], $status, $role);
        $base = json_decode($f->exported, true);
        $with = function (string $key, array $changes) use ($base): string {
            $copy = $base;
            $env = ($changes['env'] ?? []) + ($copy['resources'][$key]['env'] ?? []);
            $copy['resources'][$key] = array_replace_recursive($copy['resources'][$key], $changes);
            if (isset($changes['env'])) {
                $copy['resources'][$key]['env'] = $env;
            }

            return json_encode($copy, JSON_PRESERVE_ZERO_FRACTION);
        };
        $app = fn (array $more = []): array => $more + ['type' => 'application', 'server' => 'store server', 'build' => ['pack' => 'dockerimage'], 'image' => ['name' => 'nginx']];

        foreach (['anonymous' => 401, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'scopedResource' => 403, 'foreign' => 404] as $role => $status) {
            $plan($f->exported, $status, $role);
        }
        $plan($f->exported, 404, uuid: 'missing');
        foreach ([null, '', 5, ['x']] as $value) {
            $plan($value, 422);
        }
        $call('POST', '/api/v1/environments/store-environment/config/plan', null, 422);
        $plan($f->exported);
        $plan($f->exported, 200, 'read');

        // The structure of the file
        foreach ([
            '{', '{"a":1', "{\"a\":\"\x01\"}", '[]', '[1]', '"x"', 'null', '{"version":2}', '{"resources":{}}', '{"version":1}', '{"version":1,"resources":[],"environments":{}}',
            '{"version":1,"x-note":1,"other":1,"project":"","resources":{"Web":{},"a":5,"b":{"type":"x","enabled":true},"c":{"type":"redis","env":5}},"environments":{"production":5,"1":{"branch":"x"}}}',
            '{"version":1,"minimum_coolify_version":"99.0.0","resources":{},"environments":{"production":{"branch":"main"}}}',
            '{"version":1,"minimum_coolify_version":"x","resources":{},"environments":{"production":{"branch":""},"b":{"branch":"x","y":1},"c":{"branch":"x"}}}',
            '{"version":1,"minimum_coolify_version":"4.0.0","resources":{},"environments":{"staging":{"branch":"main"}}}',
            $file(['a' => ['type' => 'redis', 'env' => ['1A' => ['value' => 'x'], 'A' => null, 'B' => ['value' => 5], 'C' => ['value' => 'x', 'ref' => 'team.X'], 'D' => ['required' => false], 'E' => ['generate' => 'x', 'length' => 5], 'F' => ['ref' => 'x'],
                'G' => ['generate' => 'uuid', 'length' => 20, 'rotation' => -1], 'H' => ['value' => 'x', 'rotation' => 1, 'literal' => 'yes', 'containers' => ['a b']], 'I' => ['value' => 'x', 'preview' => ['value' => 5, 'preview' => []], 'extra' => 1]]]]),
            $file(['a' => ['type' => 'redis']], ['moved' => [['from' => 'a', 'to' => 'B!'], 5, ['x' => 1]], 'unmanage' => ['a', 'B!', 5]], ['import' => [['to' => 'x', 'uuid' => ''], 5, ['to' => 'B!']]]),
            $file(['a' => ['type' => 'redis']], ['moved' => 'x', 'unmanage' => 'x'], ['import' => 'x', 'resources' => ['b' => [], 'a' => ['type' => 'mysql', 'enabled' => 'x']]]),
            $file(['a' => ['type' => 'redis']], [], ['import' => [['to' => 'x', 'uuid' => 'y']], 'resources' => ['b' => ['server' => 'x'], 'a' => ['type' => 'mysql']]]),
            $file(['a' => ['type' => 'redis', 'env' => ['X' => ['ref' => 'resource.b.host']]], 'b' => ['type' => 'redis', 'env' => ['Y' => ['ref' => 'resource.a.host'], 'Z' => ['ref' => 'resource.gone.port']]]]),
        ] as $raw) {
            $plan($raw, 422);
        }

        // Changes of each group
        foreach ([
            ['web', ['image' => ['tag' => '2'], 'description' => 'New', 'name' => 'Web', 'domains' => ['HTTPS://Web.Example.com/', 'https://new.example.com'], 'settings' => ['is_debug_enabled' => false], 'ports' => ['mappings' => '80:80']]],
            ['web', ['env' => ['PLAIN' => ['value' => 'x'], 'VALUE' => ['value' => 'kept', 'literal' => true], 'ADDED' => ['ref' => 'team.X', 'preview' => ['value' => 'y']], 'MADE' => ['generate' => 'password', 'rotation' => 2], 'EMPTY' => ['required' => true]]]],
            ['web', ['storages' => ['more' => ['mount' => '/more', 'external' => true, 'preview_suffix' => false], 'data' => ['mount' => '/other']], 'files' => ['/etc/app.conf' => ['content' => 'b'], '/etc/dir' => ['is_directory' => true]], 'scheduled_tasks' => ['clean' => ['timeout' => 5], 'new' => ['command' => 'x', 'frequency' => 'daily', 'enabled' => true]]]],
            ['web', ['storage_backups' => ['logs' => ['retention_s3_max_storage' => 3, 'timeout' => 60, 's3_storage' => 'archive'], 'data' => ['frequency' => '0 1 * * *', 'enabled' => false]], 'tags' => ['z', 'a'], 'secret_manager' => ['settings' => ['path' => 'other']], 'additional_servers' => ['second']]],
            ['web', ['storage_backups' => ['gone' => ['frequency' => 'never', 'disable_local_backup' => true, 'timeout' => 5, 'retention_local_amount' => 1.5, 'retention_s3_max_storage' => -1], 'logs' => ['save_s3' => true, 's3_storage' => ['broken', 'missing']]], 'additional_servers' => ['second', 'nope', ['server' => 'twin']]]],
            ['web', ['build' => ['pack' => 'x', 'install_command' => 'a; b'], 'image' => ['name' => 'a b', 'tag' => '!'], 'domains' => ['x', 'https://pack.example.com'], 'redirect' => 'x', 'ports' => ['exposes' => '80,x'], 'health_check' => ['return_code' => 5, 'path' => 'a b'], 'limits' => ['cpus' => 'x', 'memory_swappiness' => 'x'], 'ip_allowlist' => '1.1.1.1, x', 'files' => ['../x' => ['content' => 'x'], '/a;b' => []]]],
            ['web', ['domains' => ['https://pack.example.com/x', 'https://pack.example.com']]],
            ['web', ['build' => ['unknown' => 1], 'extra' => 1, 'settings' => ['nope' => true], 'storages' => ['data' => ['mount' => '/x', 'nope' => 1]], 'additional_servers' => [['server' => 'second', 'x' => 1]], 'x-ignored' => 1]],
            ['web', ['server' => 'second', 'destination' => 'a']],
            ['web', ['scaling' => ['replicas' => 3, 'load_balancer' => ['strategy' => 'least_time']], 'ports' => ['mappings' => '80:80']]],
            ['web', ['scaling' => ['replicas' => 3], 'additional_servers' => ['second']]],
            ['web', ['scaling' => ['replicas' => 30, 'load_balancer' => ['strategy' => 'x']]]],
            ['web', ['ports' => ['exposes' => '3000,4000'], 'build' => ['watch_paths' => ['a', 'b'], 'nginx_configuration' => "server {\n}"], 'labels' => "a=b\n", 'swarm' => ['placement_constraints' => 'node.role==worker'], 'noindex_domains' => ['https://web.example.com'], 'domain_port_overrides' => ['https://web.example.com' => 3000]]],
            ['stack', ['storages' => ['x' => ['mount' => '/x']], 'files' => ['/x' => ['content' => 'x']], 'env' => ['A' => ['value' => 'x', 'containers' => ['web', 'gone']]], 'storage_backups' => ['data' => ['frequency' => 'daily']], 'compose' => ['domains' => ['web' => ['domain' => 'https://stack.example.com']]]]],
            ['pack', ['env' => ['A' => ['value' => 'x', 'containers' => ['web', 'gone'], 'preview' => ['value' => 'y', 'containers' => ['b']]]], 'services' => ['web' => ['domains' => ['https://web.example.com'], 'is_gzip_enabled' => true, 'max_restart_count' => 3], 'gone' => ['description' => 'x'], 'worker' => ['redirect' => 'www']]]],
            ['pack', ['storage_backups' => ['data' => ['frequency' => 'daily'], 'outside' => ['frequency' => 'daily'], 'share' => ['frequency' => 'daily']], 'settings' => ['redact_all_env_values_in_logs' => false], 'connect_to_docker_network' => true, 'maintenance' => ['enabled' => true, 'page' => '<b>']]],
            ['pack', ['compose' => "services:\n  web:\n    image: nginx\n"]],
            ['pack', ['compose' => "services:\n  web: [\n"]],
            ['pack', ['compose' => "services:\n  'a;b':\n    image: x\n"]],
            ['pack', ['compose' => "volumes: {}\n", 'secret_manager' => ['token' => 'missing']]],
            ['pack', ['template' => 'nope']],
            ['db', ['image' => 'postgres:14', 'public' => ['enabled' => true, 'port' => 5433], 'credentials' => ['user' => 'other'], 'config' => ['file' => 'x = 1'], 'backups' => [['timeout' => 60, 's3_storage' => 'archive'], ['frequency' => 'hourly', 's3_storage' => 'missing']], 'storages' => ['more' => ['mount' => '/more']], 'storage_backups' => ['postgres-data' => ['frequency' => 'daily'], 'x' => ['frequency' => 'daily']]]],
            ['db', ['image' => 'a b', 'public' => ['port' => 99999, 'enabled' => 'x'], 'limits' => ['memory_swappiness' => 500], 'env' => ['A' => ['value' => 'x', 'containers' => ['web']]], 'scheduled_tasks' => ['x' => []]]],
            ['db', ['image' => 'postgres:15.1@sha256:abc', 'limits' => ['memory' => '1g', 'cpu_shares' => '2048'], 'init_scripts' => ['x']]],
            ['db', ['type' => 'mysql']],
            ['cache', ['env' => ['REDIS_PASSWORD' => ['value' => 'x']], 'ssl' => ['enabled' => true]]],
        ] as [$key, $changes]) {
            $plan($with($key, $changes));
        }
        $template = $base;
        unset($template['resources']['pack']['compose']);
        foreach (['pgadmin', 'umami'] as $name) {
            $template['resources']['pack']['template'] = $name;
            $plan(json_encode($template));
        }

        // Without resources, variables or groups
        foreach ([['web', 'env'], ['web', 'storages'], ['web', 'files'], ['web', 'storage_backups'], ['web', 'secret_manager'], ['web', 'image'], ['web', 'build'], ['db', 'backups'], ['db', 'image'], ['pack', 'services'], ['web', null], ['db', null]] as [$key, $group]) {
            $copy = $base;
            if ($group === null) {
                unset($copy['resources'][$key]);
            } else {
                unset($copy['resources'][$key][$group]);
            }
            $plan(json_encode($copy));
        }
        $copy = $base;
        unset($copy['resources']['web']['env']['VALUE'], $copy['resources']['web']['storages']['data'], $copy['resources']['web']['scheduled_tasks']);
        $copy['resources']['web']['storage_backups'] = (object) [];
        $plan(json_encode($copy));
        $plan($file([]));

        // Keys, imports and references
        $copy = $base;
        $copy['resources'] += ['site' => $copy['resources']['web'], 'own' => $copy['resources']['db']];
        unset($copy['resources']['web'], $copy['resources']['db'], $copy['resources']['cache']);
        $copy['moved'] = [['from' => 'web', 'to' => 'site'], ['from' => 'gone', 'to' => 'other'], ['from' => 'db', 'to' => 'pack']];
        $copy['unmanage'] = ['cache', 'gone'];
        $plan(json_encode($copy));
        $copy = $base;
        $copy['environments']['production']['import'] = [];
        $copy['resources'] += ['mine' => $app(), 'lite' => ['type' => 'sqlite']];
        foreach (['mine' => 'store-application', 'lite' => 'store-sqlite', 'web' => 'store-web', 'db' => 'store-database', 'cache' => 'missing', 'stack' => 'store-web', 'pack' => 'store-service'] as $to => $uuid) {
            $copy['environments']['production']['import'][] = ['to' => $to, 'uuid' => $uuid];
        }
        $plan(json_encode($copy));
        $plan($file([
            'a' => $app(['env' => ['HOST' => ['ref' => 'resource.b.host'], 'PORT' => ['ref' => 'resource.b.port'], 'URL' => ['ref' => 'resource.lite.internal_url'], 'LITE' => ['ref' => 'resource.lite.port'], 'SERVICE' => ['ref' => 'resource.s.host'], 'DB' => ['ref' => 'resource.d.port']]]),
            'b' => $app(['ports' => ['exposes' => '']]), 'd' => ['type' => 'postgresql'], 'lite' => ['type' => 'sqlite'], 's' => ['type' => 'service', 'template' => 'umami', 'compose' => 'x'],
        ]));
        $plan($file(['z' => ['type' => 'redis', 'env' => ['A' => ['ref' => 'resource.b.port']]], 'b' => ['type' => 'redis']], [], ['resources' => ['z' => ['env' => ['A' => null, 'B' => ['value' => 'x']], 'limits' => ['memory' => '1g']], 'b' => ['enabled' => false], 'c' => ['type' => 'mysql', 'server' => 'second', 'destination' => 'a']]]));

        // Servers and credentials
        foreach ([['server' => ''], ['server' => 5], ['server' => 'Store server'], ['server' => 'twin'], ['server' => 'away'], ['server' => 'empty'], ['server' => 'second'], ['server' => 'second', 'destination' => 'x'], ['destination' => 'x'],
            ['source' => ['github_app' => 'github']], ['source' => ['github_app' => 'github', 'deploy_key' => 'x']], ['source' => ['deploy_key' => 'same key']], ['source' => ['gitlab_app' => 'x']], ['source' => ['gitea_app' => 'x']]] as $changes) {
            $plan($file(['a' => $app($changes)]));
        }
        foreach ([['token' => 'vault'], ['token' => 5], ['token' => 'doppler', 'settings' => ['project' => 'p', 'config' => 'c', 'path' => 'x']], ['token' => 'infisical', 'settings' => ['x']], ['token' => 'infisical', 'settings' => ['project_id' => 'p', 'environment' => 'e', 'nope' => 1]],
            [['name' => 'a', 'token' => 'doppler', 'settings' => ['project' => 'p', 'config' => 'c']], ['name' => 'a', 'token' => 'vault'], ['name' => 'B', 'token' => 'x'], 'x', ['token' => 'vault']]] as $sources) {
            $plan($file(['a' => $app(['secret_manager' => $sources, 'env' => ['A' => ['value' => '{{vault.KEY}} {{vault.b.KEY}} {{vault.B.KEY}}', 'preview' => ['ref' => 'vault.a.KEY']], 'B' => ['ref' => 'vault.c.KEY']]])]));
        }
        $plan($file(['a' => $app(['env' => ['A' => ['ref' => 'vault.KEY'], 'B' => ['value' => '{{vault.x.KEY}}']]])]));

        // Another environment: without a link, and a link that follows a branch
        $plan($file(['new' => ['type' => 'redis']]), uuid: 'store-unlinked');
        $plan($file(['new' => ['type' => 'redis', 'server' => 'store server']]), uuid: 'store-unlinked');
        $plan($file(['new' => ['type' => 'redis']]), uuid: 'store-staging');
        $plan('{"version":1,"resources":{},"environments":{"staging":{"branch":"next"}}}', 422, uuid: 'store-staging');

        // Retry
        $retry = fn (string $uuid): string => "/api/v1/config/revisions/$uuid/retry";
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'foreign' => 404] as $role => $status) {
            $call('POST', $retry('store-safe'), null, $status, $role);
        }
        $call('POST', $retry('missing'), null, 404);
        $call('POST', $retry('store-without-file'), null, 422);
        foreach (['store-broken', 'store-exported', 'store-safe', 'store-nothing'] as $uuid) {
            $call('POST', $retry($uuid), null, 202);
        }

        // Resume
        foreach (['anonymous' => 401, 'read' => 403, 'member' => 403, 'granted' => 403, 'foreign' => 404] as $role => $status) {
            $call('POST', '/api/v1/config/links/store-link/resume', null, $status, $role);
        }
        $call('POST', '/api/v1/config/links/store-link/resume', ['confirm' => true], 403, 'write');
        // An intended difference: Go shows no values to a token without read:sensitive. LaravelGoAccessTest checks it.
        $call('POST', '/api/v1/config/links/store-empty-link/resume', null, 200, 'write');
        $call('POST', '/api/v1/config/links/store-git/resume', ['confirm' => '0'], 200);
        $call('POST', '/api/v1/config/links/store-git/resume', ['confirm' => '1'], 200);
        $call('POST', '/api/v1/config/links/store-link/resume', ['confirm' => 'on'], 200);
        $call('POST', '/api/v1/config/links/store-empty-link/resume', null, 200);
        $call('POST', '/api/v1/config/links/store-empty-link/resume', ['confirm' => 1], 200);
        $call('POST', '/api/v1/config/links/store-broken-link/resume', null, 422);
        $call('POST', '/api/v1/config/links/store-broken-link/resume', ['confirm' => 1], 200);

        // Update
        $link = '/api/v1/config/links/store-link';
        foreach (['anonymous' => 401, 'read' => 403, 'member' => 403, 'granted' => 403, 'foreign' => 404] as $role => $status) {
            $call('PATCH', $link, ['auto_apply' => false], $status, $role);
        }
        // An intended difference: a refused server also cancels the change of auto_apply in Go. The case go_rules checks it.
        foreach ([[], ['auto_apply' => 'x'], ['server_uuid' => null], ['server_uuid' => 5], ['server_uuid' => 'store-server', 'destination_uuid' => 5], ['server_uuid' => 'other-server', 'auto_apply' => true], ['server_uuid' => 'store-away'], ['server_uuid' => 'store-server', 'destination_uuid' => 'store-second-a']] as $body) {
            $call('PATCH', $link, $body, 422);
        }
        $call('PATCH', $link, ['server_uuid' => 'store-second-server'], 403, 'write');
        // The link applies changes automatically already, so auto_apply needs the deploy ability only after it was off.
        $call('PATCH', $link, ['auto_apply' => '1'], 200);
        $call('PATCH', $link, ['auto_apply' => '1'], 200, 'write');
        $call('PATCH', $link, ['auto_apply' => '0'], 200, 'write');
        $call('PATCH', $link, ['auto_apply' => '1'], 403, 'write');
        $call('PATCH', $link, ['auto_apply' => '1'], 200);
        $call('PATCH', $link, ['server_uuid' => 'store-second-server', 'destination_uuid' => 'store-second-a', 'auto_apply' => 0], 200);
        $call('PATCH', '/api/v1/config/links/store-git', ['server_uuid' => 'store-second-server'], 200);
        $call('PATCH', '/api/v1/config/links/store-empty-link', ['server_uuid' => 'store-server', 'destination_uuid' => ''], 200);
    },
];
