<?php

use App\Models\LocalPersistentVolume;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledVolumeBackup;
use App\Models\ServiceDatabase;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandaloneInfluxdb;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneRedis;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Spatie\Activitylog\Models\Activity;

return static function (object $f, Closure $get): void {
    $scoped = function (array $abilities, string $scope, string $uuid) use ($f): string {
        $token = $f->user->createToken('scoped', $abilities, teamId: $f->team->id);
        $token->accessToken->update(['scopes' => [['scope' => $scope, 'uuid' => $uuid]]]);

        return $token->plainTextToken;
    };
    $f->member->teams()->updateExistingPivot($f->team->id, ['access' => json_encode([
        ['scope' => 'team', 'levels' => ['read']],
        ['scope' => 'project', 'uuid' => $f->project->uuid, 'levels' => ['read:sensitive']],
    ])]);
    $writer = User::factory()->create();
    $writer->teams()->attach($f->team, ['role' => 'member', 'access' => json_encode([
        ['scope' => 'environment', 'uuid' => $f->environment->uuid, 'levels' => ['write']],
    ])]);
    $sensitive = ['read', 'read:sensitive'];
    // Each reader sees another part of the resource, its project and its team.
    $readers = [
        'read', 'sensitive', 'root', 'write', 'member', 'project',
        $scoped($sensitive, 'project', $f->project->uuid),
        $scoped($sensitive, 'environment', $f->environment->uuid),
    ];
    $narrow = ['server' => $scoped($sensitive, 'server', $f->server->uuid)];
    foreach (['application', 'service', 'database'] as $type) {
        $narrow[$type] = $scoped($sensitive, 'resource', $f->{$type}->uuid);
    }
    $members = [];
    foreach ([$f->member, $writer] as $user) {
        $scope = $user->is($writer) ? ['scope' => 'environment', 'uuid' => $f->environment->uuid] : ['scope' => 'project', 'uuid' => $f->project->uuid];
        $token = $user->createToken('grant', $sensitive, teamId: $f->team->id);
        $token->accessToken->update(['scopes' => [$scope]]);
        $members[] = $readers[] = $token->plainTextToken;
    }
    // $visible: the tokens for one server or one resource that see the path. The others must get a 404.
    $everywhere = function (string $path, string ...$visible) use ($get, $readers, $narrow): void {
        foreach ($readers as $reader) {
            $get($path, $reader === 'write' ? 403 : 200, $reader);
        }
        foreach ($narrow as $type => $token) {
            $get($path, in_array($type, $visible, true) ? 200 : 404, $token);
        }
    };

    $shared = [
        ['team', 'TEAM_OPEN', 'team-open-value', false],
        ['team', 'TEAM_LOCKED', 'team-locked-value', true],
        ['team', 'TEAM_UNUSED', 'team-unused-value', true],
        ['project', 'PROJECT_OPEN', "project 'open' \$value", false],
        ['environment', 'ENV_OPEN', 'environment-open-value', false],
        ['environment', 'ENV_LOCKED', 'environment/locked"value', true],
        ['server', 'SERVER_OPEN', 'server-open-value', false],
    ];
    foreach ($shared as [$type, $key, $value, $locked]) {
        SharedEnvironmentVariable::create([
            'type' => $type, 'key' => $key, 'value' => $value, 'is_shown_once' => $locked, 'team_id' => $f->team->id,
            'project_id' => $type === 'project' ? $f->project->id : null,
            'environment_id' => $type === 'environment' ? $f->environment->id : null,
            'server_id' => $type === 'server' ? $f->server->id : null,
        ]);
    }
    $variables = [
        ['key' => 'PLAIN', 'value' => 'ordinary-visible-value'],
        ['key' => 'APP_ENV', 'value' => 'production'],
        ['key' => 'BIND', 'value' => '127.0.0.1:8080'],
        ['key' => 'ACCESS_PIN', 'value' => '12345678901'],
        ['key' => 'SERVICE_URL_WEB', 'value' => 'https://web.example.test/start'],
        ['key' => 'SHORT', 'value' => 'abc'],
        ['key' => 'SHORT_LOCKED', 'value' => 'zebra', 'is_shown_once' => true],
        ['key' => 'LOCKED', 'value' => 'locked/välue "x"', 'is_shown_once' => true],
        ['key' => 'LITERAL', 'value' => "it's a literal value", 'is_literal' => true],
        ['key' => 'LINES', 'value' => "first secret line\nsecond secret line", 'is_multiline' => true],
        ['key' => 'JSON_VALUE', 'value' => '{"nested":"json secret"}'],
        ['key' => 'FROM_TEAM', 'value' => 'pre-{{team.TEAM_OPEN}}-post'],
        ['key' => 'FROM_LOCKED', 'value' => '{{ team.TEAM_LOCKED }}'],
        ['key' => 'FROM_PROJECT', 'value' => '{{project.PROJECT_OPEN}}'],
        ['key' => 'FROM_ENV', 'value' => '{{environment.ENV_LOCKED}}'],
        ['key' => 'FROM_SERVER', 'value' => '{{server.SERVER_OPEN}}'],
        ['key' => 'UNKNOWN', 'value' => '{{team.MISSING}} {{other.THING}}'],
        ['key' => 'NO_MANAGER', 'value' => '{{vault.MISSING}}-manager'],
        ['key' => 'EMPTY', 'value' => ''],
    ];
    $text = implode("\n", [
        'ordinary-visible-value ORDINARY production 127.0.0.1:8080 12345678901 https://web.example.test/start abc',
        'zebra zebras zebra_x "zebra" (zebra) zebra', 'locked/välue "x" locked\/välue \"x\" locked%2Fv%C3%A4lue%20%22x%22',
        "it's a literal value it'\\''s a literal value 'it'\\''s a literal value'", 'first secret line and second secret line, first secret line\nsecond secret line',
        '{"nested":"json secret"} pre-team-open-value-post team-open-value team-locked-value team-unused-value',
        "project 'open' \$value project \\'open\\' \$value project ''open'' \$\$value", 'environment/locked"value environment-open-value server-open-value',
        '{{vault.MISSING}}-manager',
        'Authorization: Basic abcdef more', 'https://x-access-token:ghs_abc@github.com oauth2:abc@gitlab.com', 'postgres://app:pa:ss@db/x redis://:nouser@h',
        'mail person.name+tag@example.test now', 'Bearer abc.def.ghi, bearer token123;', 'ghp_'.str_repeat('a', 36).' ghp_short',
        'glpat-'.str_repeat('b', 20).' AKIA'.str_repeat('C', 16), 'aws_secret_access_key="'.str_repeat('d', 40).'"', 'api-key: '.str_repeat('e', 16),
        "-----BEGIN RSA PRIVATE KEY-----\nMIIabc\n-----END RSA PRIVATE KEY-----", 'Failed to refresh token: Connection refused', 'token: Connection', "'DB_PASSWORD=a b' \"password = c d\"",
        'smtp_password="x\"y" github-token=abc, MY_SECRET_NAME: value', 'password=<REDACTED> password: "quoted: value"', '"password":"in json","token":null}', "\e[31mred\e[0m bell\x07 tab\tend",
        'monkey=banana secret = , credentials[0]=x cookie=a=b', 'passwords=plural compass=north',
    ]);
    $give = function ($resource) use ($variables): void {
        $resource->environment_variables()->delete();
        foreach ($variables as $variable) {
            $resource->environment_variables()->create($variable + ['is_preview' => false]);
        }
    };

    // Database backup messages.
    $location = array_intersect_key($f->database->getAttributes(), array_flip(['environment_id', 'destination_id', 'destination_type']));
    // The ids differ on purpose: PHP fails with 500 when a listed database has the same id as a database of
    // another engine that is not in the list and has a backup message.
    $keydb = StandaloneKeydb::forceCreate($location + ['id' => 101, 'name' => 'keydb', 'keydb_password' => 'keydb-column-secret', 'is_public' => true, 'public_port' => 7001]);
    $influx = StandaloneInfluxdb::forceCreate($location + ['id' => 201, 'name' => 'influx', 'influxdb_admin_password' => 'short', 'influxdb_admin_token' => 'influx-token-value']);
    foreach ([$f->database, $keydb, $influx] as $index => $database) {
        $give($database);
        $database->update(['redact_all_env_values_in_logs' => $index !== 1]);
        $secret = [$f->database->postgres_password, 'keydb-column-secret', 'short influx-token-value'][$index];
        $backup = ScheduledDatabaseBackup::create([
            'team_id' => $f->team->id, 'database_id' => $database->id, 'database_type' => $database->getMorphClass(), 'frequency' => '0 4 * * *',
        ]);
        foreach ([$text."\n".$secret, null, '', '0', "bad \xC3\x28"] as $second => $message) {
            $execution = $backup->executions()->create(['status' => 'failed', 'filename' => 'x']);
            DB::table('scheduled_database_backup_executions')->where('id', $execution->id)
                ->update(['message' => $second === 4 ? 'plain end' : $message, 'created_at' => "2025-01-03 02:00:0$second"]);
        }
        $base = "/api/v1/databases/{$database->uuid}/backups";
        $visible = $database->is($f->database) ? ['database'] : [];
        $everywhere($base, ...$visible);
        $everywhere("$base/{$backup->uuid}/executions", ...$visible);
        $shown = $get("$base/{$backup->uuid}/executions", 200, 'sensitive')->json('4.message');
        expect($shown)->not->toContain($secret)->not->toContain('team-locked-value')->not->toContain('locked/välue');
        expect($get("$base/{$backup->uuid}/executions", 200)->json('4.message'))->toBeNull();
    }
    $everywhere('/api/v1/databases', ...array_keys($narrow));

    $volume = LocalPersistentVolume::create(['name' => 'data', 'mount_path' => '/data', 'resource_id' => $f->database->id, 'resource_type' => $f->database->getMorphClass()]);
    $backup = ScheduledVolumeBackup::create(['team_id' => $f->team->id, 'backupable_id' => $volume->id, 'backupable_type' => $volume->getMorphClass(), 'frequency' => '0 3 * * *']);
    $backup->executions()->create(['status' => 'failed', 'message' => $text]);
    $everywhere("/api/v1/databases/{$f->database->uuid}/storages/{$volume->uuid}/backups/executions", 'database');

    // Import and activity output.
    $component = ServiceDatabase::create(['service_id' => $f->service->id, 'name' => 'store', 'image' => 'postgres:17']);
    $activity = fn (string $uuid, ?string $operation, mixed $log): Activity => tap(new Activity, fn ($entry) => $entry->forceFill([
        'log_name' => 'default', 'description' => is_string($log) ? $log : json_encode($log),
        'properties' => ['team_id' => $f->team->id, 'type_uuid' => $uuid, 'operation' => $operation, 'status' => 'finished', 'exitCode' => 0],
    ])->save());
    $log = [
        ['order' => 3, 'output' => "tail password=x\n", 'type' => 'stdout'],
        ['order' => 1, 'output' => $text, 'type' => 'stderr'],
        ['order' => 2, 'output' => "\nüber </b> & middle\n"],
    ];
    foreach ([$log, [], 'not json', ''] as $value) {
        $import = $activity($f->database->uuid, 'database_import', $value);
        $everywhere("/api/v1/databases/{$f->database->uuid}/imports/{$import->id}", 'database');
        $start = $activity($f->service->uuid, null, $value);
        $everywhere("/api/v1/services/{$f->service->uuid}/activities/{$start->id}", 'service');
        $import = $activity($component->uuid, 'database_import', $value);
        $everywhere("/api/v1/services/{$f->service->uuid}/databases/{$component->uuid}/imports/{$import->id}", 'service');
    }

    // Generated Compose files.
    $generated = "services:\n  web:\n    environment:\n".implode("\n", array_map(fn (string $line): string => '      - '.$line, explode("\n", $text)))
        ."\n      git: git-pass-word ".base64_encode('git-user:git-pass-word')." zebrazebra team-locked-valuezebra\n";
    $composes = [
        "services:\n  web:\n    environment:\n      A: '{{team.TEAM_OPEN}}'\n",
        "services:\n  web:\n    environment:\n      A: \"\\x7b\\x7bteam.TEAM_UNUSED}}\"\n      B: &a {x: '{{project.PROJECT_OPEN}}'}\n      C: *a\n",
        "services:\n  web:\n    &anchor\n    image: '{{environment.ENV_OPEN}}'\n",
        "services: [unclosed {{server.SERVER_OPEN}}\n",
        null,
    ];
    $f->application->update(['git_https_username' => 'git-user', 'git_https_password' => 'git-pass-word']);
    foreach ([$f->application, $f->service] as $resource) {
        $type = $resource->is($f->application) ? 'applications' : 'services';
        foreach ([false, true] as $withVariables) {
            if ($withVariables) {
                $give($resource);
                if ($type === 'applications') {
                    $resource->environment_variables()->create(['key' => 'PREVIEW_LOCKED', 'value' => 'ORDINARY', 'is_preview' => true, 'is_shown_once' => true]);
                }
            }
            foreach ($composes as $compose) {
                DB::table($type)->where('id', $resource->id)->update(['docker_compose_raw' => $compose ?? ($type === 'services' ? '' : null), 'docker_compose' => $generated]);
                $everywhere("/api/v1/$type/{$resource->uuid}", rtrim($type, 's'));
            }
        }
        $shown = $get("/api/v1/$type/{$resource->uuid}", 200, 'sensitive')->json('docker_compose');
        expect($shown)->toContain('<locked>')->toContain('team-open-value')->not->toContain('team-locked-value')->not->toContain('team-unused-value');
        foreach ($members as $member) {
            expect($get("/api/v1/$type/{$resource->uuid}", 200, $member)->json('docker_compose'))->not->toContain('team-open-value')->not->toContain('server-open-value');
        }
        $everywhere("/api/v1/$type", ...array_keys($narrow));
    }

    // Connection URLs that contain a password from a variable.
    $redis = StandaloneRedis::forceCreate($location + ['name' => 'redis', 'image' => 'redis:7.2', 'redis_conf' => null, 'is_public' => true, 'public_port' => 7002]);
    $stored = ['pass$word' => false, '{{team.TEAM_OPEN}}' => false, '{{project.PROJECT_OPEN}}x' => false, '{{team.TEAM_LOCKED}}' => false, '{{team.MISSING}}' => false, '{{vault.KEY}}' => false, '' => false, 'locked-pass' => true];
    foreach ([$redis, $keydb] as $database) {
        foreach ([false, true] as $legacy) {
            foreach ($stored as $password => $locked) {
                $database->environment_variables()->delete();
                $database->environment_variables()->create(['key' => 'REDIS_PASSWORD', 'value' => $password, 'is_shown_once' => $locked, 'is_literal' => $legacy]);
                $database->environment_variables()->create(['key' => 'REDIS_USERNAME', 'value' => 'user name']);
                DB::table($database->getTable())->where('id', $database->id)->update(['legacy_password_quoting' => $legacy]);
                foreach (['read', 'sensitive', ...$members] as $reader) {
                    $get("/api/v1/databases/{$database->uuid}", 200, $reader);
                }
            }
        }
    }
    $database = $redis;
    $database->environment_variables()->where('key', 'REDIS_USERNAME')->update(['is_shown_once' => true]);
    $database->environment_variables()->where('key', 'REDIS_PASSWORD')->update(['is_shown_once' => false]);
    $get("/api/v1/databases/{$redis->uuid}", 200, 'sensitive')->assertJsonPath('internal_db_url', null);
    $environment = "/api/v1/projects/{$f->project->uuid}/{$f->environment->uuid}";
    $everywhere($environment, 'application', 'service', 'database');
    $everywhere('/api/v1/resources', ...array_keys($narrow));
};
