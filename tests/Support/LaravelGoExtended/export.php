<?php

use App\Models\Application;
use App\Models\ApplicationSetting;
use App\Models\EnvironmentConfigLink;
use App\Models\GithubApp;
use App\Models\IntegrationToken;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledTask;
use App\Models\ScheduledVolumeBackup;
use App\Models\Server;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDocker;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use App\Models\Tag;
use App\Services\ProjectConfig\AdapterRegistry;
use App\Services\ProjectConfig\Field;
use App\Services\ProjectConfig\FieldMap;
use Illuminate\Database\QueryException;
use Illuminate\Support\Facades\DB;

return static function (object $f, Closure $get): void {
    // Go reads the managed fields from this file. The PHP registry stays the source.
    $managed = fn (FieldMap $map): array => array_values(array_map(fn (Field $field): array => [
        'table' => $field->table ?? $map->table,
        'column' => $field->column,
        'path' => preg_replace('/^services\.\*\./', '', $field->path),
        'default' => $field->default,
        'json' => $field->jsonType,
        'format' => $field->format ?? '',
        'cast' => (match ($field->table ?? $map->table) {
            'application_settings' => new ApplicationSetting,
            'service_applications' => new ServiceApplication,
            'service_databases' => new ServiceDatabase,
            default => null,
        })?->getCasts()[$field->column] ?? '',
    ], $map->managed()));
    $fields = [];
    foreach (app(AdapterRegistry::class)->all() as $adapter) {
        $model = new ($adapter->modelClass());
        $list = array_map(fn (array $field): array => $field['table'] === $model->getTable()
            ? ['cast' => $model->getCasts()[$field['column']] ?? ''] + $field : $field, $managed($adapter->fieldMap()));
        $fields[$adapter->type()] = ['table' => $model->getTable(), 'model' => class_basename($model), 'fields' => $list];
        if ($adapter->type() === 'service') {
            $fields['service']['applications'] = $managed($adapter->childTables()['service_applications']);
            $fields['service']['databases'] = $managed($adapter->childTables()['service_databases']);
        }
    }
    // One line for each field keeps a change readable.
    $json = preg_replace('/\{"(cast|table)":("[^"]*"),"(?!model)/', "\n$0", json_encode($fields, JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES))."\n";
    $path = base_path('backend/internal/apiexport/fields.json');
    if (getenv('UPDATE_EXPORT_FIELDS')) {
        file_put_contents($path, $json);
    }
    expect(file_get_contents($path))->toBe($json, 'Run this case with UPDATE_EXPORT_FIELDS=1 and build the Go binary again.');

    $environment = "/api/v1/environments/{$f->environment->uuid}/config/export";
    $application = "/api/v1/applications/{$f->application->uuid}/config/export";
    foreach ([$environment, $application] as $export) {
        $get($export, 401, 'anonymous');
        $get($export, 403, 'deploy');
        $get($export, 403)->assertJsonPath('message', 'Exporting needs the read:sensitive ability.');
        $get($export, 403, 'member');
        $get($export, 404, 'foreign');
        $get($export, 403, 'project');
        $get($export, $export === $application ? 404 : 403, 'server');
        $get($export, 200, 'root', ordered: true);
    }
    $get($application, 403, 'application');
    $get('/api/v1/environments/missing/config/export', 404, 'sensitive')->assertJsonPath('message', 'Environment not found.');
    $get('/api/v1/applications/missing/config/export', 404, 'sensitive')->assertJsonPath('message', 'Application not found.');
    $f->member->teams()->updateExistingPivot($f->team->id, ['access' => json_encode([
        ['scope' => 'project', 'uuid' => $f->project->uuid, 'levels' => ['write']],
    ])]);
    $scoped = function ($user, array $scope) use ($f): string {
        $token = $user->createToken('scoped', ['read', 'read:sensitive'], teamId: $f->team->id);
        $token->accessToken->update(['scopes' => [$scope]]);

        return $token->plainTextToken;
    };
    $granted = $scoped($f->member, ['scope' => 'project', 'uuid' => $f->project->uuid]);
    $only = $scoped($f->user, ['scope' => 'resource', 'uuid' => $f->application->uuid]);
    $whole = $scoped($f->user, ['scope' => 'environment', 'uuid' => $f->environment->uuid]);
    // A grant or a token for a part of the team does not export an environment.
    foreach ([[$granted, 403], [$only, 200], [$whole, 200]] as [$token, $status]) {
        $get($environment, 403, $token);
        $get($application, $status, $token);
    }

    $export = function () use ($get, $environment, $application, $only): array {
        $get($application, 200, 'sensitive', ordered: true)->assertJsonCount(1, 'resources');
        $get($application, 200, $only, ordered: true);

        return $get($environment, 200, 'sensitive', ordered: true)->json('resources');
    };
    $empty = $f->project->environments()->create(['name' => '0']);
    $get("/api/v1/environments/{$empty->uuid}/config/export", 200, 'sensitive', ordered: true);

    $location = array_intersect_key($f->database->getAttributes(), array_flip(['environment_id', 'destination_id', 'destination_type']));
    $databases = [
        StandaloneMysql::forceCreate($location + ['name' => '123 Größe!', 'mysql_root_password' => 'a', 'mysql_password' => 'b']),
        StandaloneMariadb::forceCreate($location + ['name' => '---', 'mariadb_root_password' => 'a', 'mariadb_password' => 'b']),
        StandaloneMongodb::forceCreate($location + ['name' => str_repeat('long name ', 9), 'mongo_initdb_root_password' => 'a']),
        StandaloneMongodb::forceCreate($location + ['name' => str_repeat('long name ', 9), 'mongo_initdb_root_password' => 'a']),
        StandaloneRedis::forceCreate($location + ['name' => 'store app', 'config_key' => 'store-app']),
        StandaloneKeydb::forceCreate($location + ['name' => 'keydb', 'config_key' => 'keydb', 'keydb_password' => 'a']),
        StandaloneDragonfly::forceCreate($location + ['name' => 'fly', 'dragonfly_password' => 'a']),
        StandaloneClickhouse::forceCreate($location + ['name' => 'click', 'clickhouse_admin_password' => 'a']),
        StandaloneSqlite::forceCreate($location + ['name' => 'lite', 'image' => 'keinos/sqlite3']),
        $f->database,
    ];
    expect($export())->toHaveKeys(['store-app', 'store-app-2', 'resource', 'resource-123-gr-e', 'keydb']);

    // Give every managed column a value other than its default.
    $models = [$f->application, $f->service, ...$databases];
    $settings = $f->application->settings;
    foreach (['other', 'empty'] as $round) {
        foreach ($models as $model) {
            $adapter = app(AdapterRegistry::class)->forModel($model);
            $tables = [$model->getTable() => $model->id] + ($model->is($f->application) ? ['application_settings' => $settings->id] : []);
            foreach ($managed($adapter->fieldMap()) as $field) {
                if (in_array($field['column'], ['name', 'destination_type', 'destination_id', 'server_id', 'source_type', 'source_id', 'private_key_id'], true)) {
                    continue;
                }
                $value = $round === 'empty' ? null : match (true) {
                    $field['column'] === 'redirect' => 'www',
                    $field['column'] === 'load_balancer_strategy' => 'least_connections',
                    $field['column'] === 'http_basic_auth_hash_algorithm' => 'argon2id',
                    $field['column'] === 'custom_network_aliases' => '["web","api one"]',
                    $field['column'] === 'custom_nginx_configuration' => base64_encode("server {\n}"),
                    $field['column'] === 'image' => 'registry.example.test/a&b:<b>1</b>',
                    $field['format'] === 'base64', $field['column'] === 'custom_labels' => base64_encode('constraint == é'),
                    $field['format'] === 'lines' => " src/**\r\n\n !docs \n",
                    $field['column'] === 'fqdn' => 'HTTPS://Example.Test:8443/Path/?a=b, http://two.test/,,three.test',
                    $field['json'] === 'object' => '{"web":{"b":1,"a":[1.5,"x"]},"10":"ten"}',
                    $field['json'] === 'array' => '["https://z.test","https://a.test"]',
                    $field['json'] === 'boolean' => ! $field['default'],
                    $field['json'] === 'integer' => 7,
                    default => 'value/ü "x"',
                };
                $casts = $field['table'] === 'application_settings' ? $settings->getCasts() : $model->getCasts();
                if ($value !== null && str_starts_with($casts[$field['column']] ?? '', 'encrypted')) {
                    $value = encrypt($value, false);
                }
                try {
                    DB::transaction(fn () => DB::table($field['table'])->where('id', $tables[$field['table']])->update([$field['column'] => $value]));
                } catch (QueryException $error) {
                    // Short columns, columns without NULL and checked columns keep their value.
                    if (! in_array($error->getCode(), ['22001', '23502', '23514', '22P02', '22003'], true)) {
                        throw $error;
                    }
                }
            }
        }
        $export();
    }

    // The parts of an application that need more than one column.
    $f->application->refresh();
    $row = DB::table('applications')->where('id', $f->application->id);
    $row->update(['build_pack' => 'dockerfile', 'dockerfile_location' => '/Dockerfile', 'custom_healthcheck_found' => true, 'health_check_enabled' => false, 'health_check_interval' => 9]);
    $export();
    $row->update(['health_check_enabled' => true]);
    DB::table('application_settings')->where('id', $settings->id)->update(['is_container_label_readonly_enabled' => false]);
    foreach (['traefik.enable=true', base64_encode("traefik.enable=true\n"), 'YWI=', 'YWI', 'YWJj==', ''] as $labels) {
        $row->update(['custom_labels' => $labels]);
        $get($application, 200, 'sensitive', ordered: true);
    }
    $key = PrivateKey::withoutEvents(fn () => PrivateKey::forceCreate(['uuid' => new_public_id(), 'team_id' => $f->team->id, 'name' => 'deploy key', 'private_key' => 'unused', 'fingerprint' => 'unused']));
    $github = GithubApp::forceCreate(['team_id' => $f->team->id, 'name' => 'github', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com']);
    foreach ([[null, null, $key->id], [GithubApp::class, $github->id, $key->id], [GithubApp::class, $github->id, null], [GithubApp::class, 99999, null], [null, null, 99999], [GithubApp::class, 0, null]] as [$type, $id, $private]) {
        DB::statement('SET session_replication_role = replica');
        $row->update(['source_type' => $type, 'source_id' => $id, 'private_key_id' => $private]);
        DB::statement('SET session_replication_role = DEFAULT');
        $get($application, 200, 'sensitive', ordered: true);
    }
    $other = Server::factory()->create(['team_id' => $f->team->id, 'name' => 'a server']);
    $second = StandaloneDocker::create(['name' => 'second', 'network' => 'second', 'server_id' => $f->server->id]);
    $f->application->additional_networks()->attach($other->standaloneDockers()->first()->id, ['server_id' => $other->id]);
    $f->application->additional_networks()->attach($second->id, ['server_id' => $f->server->id]);
    $export();

    // Child records of every kind.
    $service = $f->service;
    DB::table('services')->where('id', $service->id)->update([
        'docker_compose_raw' => "services:\n  web:\n    image: x\n    environment:\n      A: \${FROM_COMPOSE:-x}\n",
        'service_type' => null, 'config_meta' => json_encode(['managed_domains' => ['web']]),
    ]);
    $web = ServiceApplication::create(['service_id' => $service->id, 'name' => 'web', 'image' => 'x', 'fqdn' => 'https://Web.test/,https://two.test']);
    $api = ServiceApplication::create(['service_id' => $service->id, 'name' => 'api', 'image' => 'x', 'fqdn' => 'https://api.test', 'is_gzip_enabled' => false, 'noindex_domains' => ['https://api.test'], 'domain_endpoints' => ['https://api.test' => ['service' => 'api']]]);
    $store = ServiceDatabase::create(['service_id' => $service->id, 'name' => 'db', 'image' => 'postgres', 'public_port' => 5433, 'is_public' => true, 'custom_type' => 'postgresql']);
    $s3 = array_map(fn (string $name): S3Storage => S3Storage::create([
        'team_id' => $f->team->id, 'name' => $name, 'key' => 'k', 'secret' => 's', 'bucket' => 'b', 'region' => 'r', 'endpoint' => 'https://s3.test', 'is_usable' => true,
    ]), ['zeta', 'alpha', '10', '9']);
    $integration = IntegrationToken::forceCreate(['team_id' => $f->team->id, 'name' => 'vault token', 'provider' => 'doppler', 'token' => 'x', 'capabilities' => ['secrets']]);
    $variables = [
        ['key' => 'ZED', 'value' => "plain\n", 'order' => 5],
        ['key' => 'ALPHA', 'value' => '{{ team.SHARED }}', 'order' => 1, 'is_buildtime' => false, 'compose_services' => ['web', 'api', 'web', '10', '9']],
        ['key' => 'VAULT', 'value' => '{{vault.source.KEY}}', 'is_literal' => true],
        ['key' => 'VALUE', 'value' => 'kept value', 'config_meta' => ['form' => 'value']],
        ['key' => 'NEEDED', 'value' => 'hidden', 'config_meta' => ['form' => 'required'], 'is_multiline' => true],
        ['key' => 'MADE', 'value' => 'hidden', 'config_meta' => ['form' => 'generate', 'generate' => 'base64', 'length' => 32, 'rotation' => 2]],
        ['key' => 'MADE_LONG', 'value' => 'hidden', 'config_meta' => ['form' => 'generate', 'length' => 20, 'rotation' => 0], 'is_runtime' => false],
        ['key' => 'REF', 'value' => 'hidden', 'config_meta' => ['form' => 'ref', 'ref' => 'project.X']],
        ['key' => 'FROM_COMPOSE', 'value' => 'x'],
        ['key' => 'SERVICE_FQDN_WEB', 'value' => 'x'],
        ['key' => 'SERVICE_URL_WEB', 'value' => 'x', 'config_meta' => ['form' => 'required']],
        ['key' => 'REDIS_PASSWORD', 'value' => 'x'],
        ['key' => 'PGADMIN_DEFAULT_EMAIL', 'value' => 'x'],
    ];
    foreach ([$f->application, $service, ...$databases] as $index => $owner) {
        $owner->environment_variables()->delete();
        foreach ($variables as $variable) {
            $created = $owner->environment_variables()->create($variable);
            DB::table('environment_variables')->where('id', $created->id)->update(['config_meta' => isset($variable['config_meta']) ? json_encode($variable['config_meta']) : null]);
        }
        $volumes = [
            "{$owner->uuid}-own-data" => ['mount_path' => '/data'], "logs_{$owner->uuid}" => ['mount_path' => '/logs', 'host_path' => '/srv', 'is_preview_suffix_enabled' => false],
            "outside$index" => ['mount_path' => '/outside', 'is_external' => true], "{$owner->uuid}_pg" => ['mount_path' => '/pg'], "10-{$owner->uuid}" => ['mount_path' => '/ten'], "9-{$owner->uuid}" => ['mount_path' => '/nine'],
        ];
        foreach ($owner->is($service) ? [$web, $store] : [$owner] as $part) {
            foreach ($volumes as $name => $data) {
                $volume = LocalPersistentVolume::create($data + ['name' => $name, 'resource_id' => $part->id, 'resource_type' => $part->getMorphClass()]);
                if ($data['mount_path'] === '/pg' || ($data['mount_path'] === '/data' && $part === $web)) {
                    continue;
                }
                $backup = ScheduledVolumeBackup::create([
                    'team_id' => $f->team->id, 'backupable_id' => $volume->id, 'backupable_type' => $volume->getMorphClass(), 'frequency' => '0 3 * * *',
                    's3_storage_id' => $data['mount_path'] === '/nine' ? null : $s3[0]->id, 'retention_max_storage_locally' => $data['mount_path'] === '/logs' ? 1.5 : 2, 'save_s3' => true, 'timeout' => 600,
                ]);
                if ($data['mount_path'] === '/logs') {
                    $backup->s3Storages()->sync(array_map(fn ($storage) => $storage->id, $s3));
                }
            }
            foreach ([['/b.conf', false, 'content é'], ['/a', true, null], ['/git', false, 'x']] as [$mount, $directory, $content]) {
                DB::table('local_file_volumes')->insert([
                    'uuid' => (string) str()->uuid(), 'fs_path' => "/x$mount", 'fs_path_hash' => hash('sha256', "/x$mount"), 'mount_path' => $mount, 'is_directory' => $directory, 'content' => $content === null ? null : encrypt($content, false),
                    'resource_id' => $part->id, 'resource_type' => $part->getMorphClass(), 'chown' => $directory ? '1000:1000' : null, 'chmod' => $directory ? null : '644', 'is_based_on_git' => $mount === '/git',
                ]);
            }
        }
        foreach (['web tag', '10', '9', 'alpha'] as $name) {
            $owner->tags()->attach(Tag::firstOrCreate(['name' => $name, 'team_id' => $f->team->id])->id);
        }
        foreach ($index % 2 ? ['default'] : ['zulu', 'default'] as $name) {
            $owner->secretManagerLinks()->create(['name' => $name, 'integration_token_id' => $integration->id, 'settings' => $name === 'zulu' ? null : ['project' => 'p', 'config' => '', 'environment' => 'e']]);
        }
        if ($index > 1) {
            foreach ([['frequency' => 'daily'], ['frequency' => '0 1 * * *', 'description' => 'Night', 'enabled' => false, 'save_s3' => false, 'dump_all' => true, 'databases_to_backup' => 'a,b', 'timeout' => 60, 'disable_local_backup' => true,
                'database_backup_retention_amount_locally' => 3, 'database_backup_retention_max_storage_locally' => 0.25, 'database_backup_retention_max_storage_s3' => 12, 'missing_backup_notification_days' => 2, 's3_storage_id' => $s3[1]->id]] as $schedule) {
                ScheduledDatabaseBackup::create($schedule + ['team_id' => $f->team->id, 'database_id' => $owner->id, 'database_type' => $owner->getMorphClass()]);
            }
        } else {
            foreach ([['name' => 'later', 'command' => 'php x', 'frequency' => 'daily'], ['name' => 'Early', 'command' => 'y', 'frequency' => '* * * * *', 'container' => 'web', 'timeout' => 20, 'enabled' => false, 'use_shell' => false]] as $task) {
                ScheduledTask::create($task + ['team_id' => $f->team->id, $index === 0 ? 'application_id' : 'service_id' => $owner->id]);
            }
        }
    }
    foreach (['ZED' => ['form' => 'value'], 'VALUE' => ['form' => 'value'], 'NEEDED' => ['follows' => true], 'ONLY_PREVIEW' => null] as $name => $meta) {
        $f->application->environment_variables()->where('key', $name)->where('is_preview', true)->delete();
        DB::table('environment_variables')->where('resourceable_type', Application::class)->where('resourceable_id', $f->application->id)->where('key', $name)->where('is_preview', true)->delete();
        $created = $f->application->environment_variables()->create(['key' => $name, 'value' => 'kept value', 'is_preview' => true]);
        DB::table('environment_variables')->where('id', $created->id)->update(['config_meta' => $meta ? json_encode($meta) : null, 'is_preview' => true]);
    }
    $resources = $export();
    expect($resources['store-service'])->toHaveKeys(['env', 'services', 'storage_backups', 'secret_manager', 'scheduled_tasks', 'tags'])
        ->and($resources['store-service']['services']['web']['domains'])->toBe(['https://web.test', 'https://two.test'])
        ->and($resources['store-service']['env'])->not->toHaveKey('FROM_COMPOSE');

    $row->update(['build_pack' => 'dockercompose', 'docker_compose_raw' => 'x: $ZED ${ALPHA}']);
    foreach (['pgadmin' => true, 'redis-insight' => false, 'missing-template' => true] as $template => $network) {
        DB::table('services')->where('id', $service->id)->update(['service_type' => $template, 'connect_to_docker_network' => $network]);
        $export();
    }

    // The link gives a branch and a default server.
    $link = EnvironmentConfigLink::create(['environment_id' => $f->environment->id, 'mode' => 'git', 'branch' => 'release', 'read_server_id' => $f->server->id]);
    $export();
    $link->update(['destination_id' => $f->destination->id, 'destination_type' => $f->destination->getMorphClass()]);
    $resources = $export();
    expect($resources['keydb'])->not->toHaveKey('server');
    $link->update(['mode' => 'api', 'read_server_id' => $other->id]);
    $export();
    $other->delete();
    $export();
};
