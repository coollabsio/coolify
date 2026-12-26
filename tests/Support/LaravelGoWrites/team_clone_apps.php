<?php

use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\CloneCases;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

return [
    'fixtures' => function (object $f): void {
        CloneCases::servers($f);
        $app = $f->application;
        CloneCases::extras($f, $app);
        $app->forceFill([
            'fqdn' => 'https://app.example.com:3000,https://www.example.com', 'config_key' => 'web', 'manual_webhook_secret_github' => 'hook', 'docker_compose' => 'services: {}', 'status' => 'running:healthy',
            'ports_exposes' => '3000', 'watch_paths' => "src/**\n!docs/**", 'custom_nginx_configuration' => 'server {}', 'custom_network_aliases' => 'web,api', 'is_http_basic_auth_enabled' => false,
        ])->save();
        $app->settings->forceFill(['custom_internal_name' => 'internal', 'custom_container_name_prefix' => 'prefix', 'is_gzip_enabled' => false, 'is_auto_deploy_enabled' => false])->save();
        $sqlite = Fixtures::database($f, 'sqlite');
        $owner = ['resource_id' => $app->id, 'resource_type' => $app->getMorphClass()];
        foreach (['store-application-data' => [], 'custom-name' => [], 'plain' => [], 'shared' => ['is_external' => true], 'sqlite-data-x' => ['standalone_sqlite_id' => $sqlite->id]] as $name => $more) {
            LocalPersistentVolume::forceCreate($more + ['name' => $name, 'mount_path' => "/$name"] + $owner);
        }
        foreach (['/data/coolify/applications/store-application/conf/a.cnf', './b.cnf', '/srv/c.cnf'] as $path) {
            LocalFileVolume::create(['fs_path' => $path, 'mount_path' => '/etc/'.basename($path), 'content' => 'a = 1', 'is_directory' => false] + $owner);
        }
        // Each production variable gets a preview copy.
        foreach (['PLAIN' => 'one', 'TEAM' => '{{ team.SECRET }}', 'NIXPACKS_NODE_VERSION' => '20', 'LAST' => 'three'] as $key => $value) {
            $app->environment_variables()->updateOrCreate(['key' => $key], ['value' => $value, 'is_multiline' => $key === 'LAST']);
        }
        $app->environment_variables()->create(['key' => 'ONLY_PREVIEW', 'value' => 'x', 'is_preview' => true]);
        DB::table('environment_variables')->where('key', 'PLAIN')->update(['config_meta' => json_encode(['a' => 1])]);

        $make = fn (string $uuid, array $more, array $settings = []): Application => tap(Application::factory()->create($more + $f->location + ['uuid' => $uuid, 'name' => $uuid]), fn (Application $app) => $app->settings->forceFill($settings)->save());
        $make('store-manual', ['fqdn' => 'https://manual.example.com', 'custom_labels' => base64_encode('a=b')], ['is_container_label_readonly_enabled' => false]);
        $make('store-compose', ['build_pack' => 'dockercompose', 'docker_compose_raw' => "services:\n  web:\n    image: nginx\n", 'docker_compose_domains' => json_encode(['web' => ['domain' => 'https://compose.example.com']])]);
        $make('store-archive', ['build_pack' => 'static', 'is_archive_source' => true, 'git_commit_sha' => 'abc', 'fqdn' => 'https://archive.example.com'], ['is_static' => true]);
        $make('store-long', ['name' => 'データデータデータデータ and more', 'fqdn' => null, 'is_http_basic_auth_enabled' => false]);
    },
    'run' => function (object $f, Calls $call): void {
        $call->random(['manual_webhook_secret_github', 'manual_webhook_secret_gitlab', 'manual_webhook_secret_bitbucket', 'manual_webhook_secret_gitea']);
        $url = '/api/v1/applications/store-application/clone';
        $here = ['destination_uuid' => 'store-destination'];
        CloneCases::refusals($call, 'application');

        // The custom names are free on another server only.
        // PHP clones an application also for a user who cannot read its shared variables, so LaravelGoAccessTest checks that.
        $call('POST', '/api/v1/applications/store-manual/clone', $here, 201, 'granted');
        $name = $call('POST', $url, $here, 201, 'write')['uuid'];
        $call('POST', "/api/v1/applications/$name/clone", $here, 201);
        $call('POST', $url, $here + ['name' => 'My clone', 'clone_volumes' => true], 201);
        $call('POST', $url, $here + ['name' => null, 'clone_volumes' => '0'], 201);

        $far = ['destination_uuid' => 'far-destination', 'clone_volumes' => true];
        $call->outside(ssh: [['match' => 'docker volume inspect', 'stdout' => '__COOLIFY_VOLUME_ABSENT__']]);
        $call('POST', $url, $far, 422);
        $call->outside(ssh: [['match' => 'docker volume inspect', 'stdout' => '__COOLIFY_VOLUME_PRESENT__']]);
        $call('POST', $url, $far, 201);
        $call('POST', $url, $far, 201);
        $call('POST', $url, ['destination_uuid' => 'far-swarm'], 201);

        foreach (['manual', 'compose', 'archive', 'long'] as $kind) {
            $call('POST', "/api/v1/applications/store-$kind/clone", $here, 201);
            $call('POST', "/api/v1/applications/store-$kind/clone", ['destination_uuid' => 'far-destination'], 201);
        }
        DB::table('servers')->update(['proxy' => json_encode(['type' => 'NONE'])]);
        $call('POST', $url, $here, 201);
        DB::table('servers')->update(['proxy' => json_encode(['type' => 'CADDY', 'status' => 'running'])]);
        $call('POST', $url, $here, 201);
    },
];
