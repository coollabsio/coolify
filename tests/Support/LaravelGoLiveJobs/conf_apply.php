<?php

use App\Jobs\ApplyEnvironmentConfigJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\DnsProviderZone;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentConfigRevision;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\IntegrationToken;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\Server;
use App\Models\SharedEnvironmentVariable;
use App\Models\User;
use App\Services\ProjectConfig\ConfigApplier;
use App\Services\ProjectConfig\ConfigRevisions;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

/*
 * Applies of a coolify.json. Link 1 is for the environment "store-environment", which has no managed resource.
 * PHP applied $live to the environment of link 2 before each case.
 */
$json = fn (array $resources, array $more = []): string => json_encode($more + ['version' => 1, 'resources' => (object) $resources, 'environments' => ['production' => ['branch' => 'main']]], JSON_UNESCAPED_SLASHES);
$on = ['server' => 'store server'];
$image = ['type' => 'application', 'build' => ['pack' => 'dockerimage'], 'image' => ['name' => 'nginx', 'tag' => '1'], 'ports' => ['exposes' => '80']] + $on;
$git = ['type' => 'application', 'source' => ['repository' => 'https://github.com/acme/api', 'branch' => 'main'], 'build' => ['pack' => 'dockerfile'], 'ports' => ['exposes' => '3000']] + $on;
$compose = <<<'YAML'
services:
  web:
    image: 'nginx:alpine'
    environment:
      - SERVICE_URL_WEB_80
      - 'APP_MODE=${APP_MODE:-prod}'
    volumes:
      - 'site:/usr/share/nginx/html'
  worker:
    image: 'busybox:latest'
    command: 'sleep infinity'
  db:
    image: 'postgres:16-alpine'
    environment:
      - 'POSTGRES_PASSWORD=${SERVICE_PASSWORD_DB}'
    volumes:
      - 'pg:/var/lib/postgresql/data'

YAML;
$live = [
    'db' => ['type' => 'postgresql', 'backups' => [['frequency' => 'daily', 'databases' => 'app', 's3_storage' => 'bucket', 'save_s3' => true], ['frequency' => '0 3 * * *', 'dump_all' => true]], 'env' => ['TZ' => ['value' => 'UTC']], 'storages' => ['extra' => ['mount' => '/extra']]] + $on,
    'web' => [
        'domains' => ['https://web.example.com', 'https://www.example.com'],
        'env' => ['MODE' => ['value' => 'live'], 'KEY' => ['value' => 'k', 'buildtime' => false, 'preview' => ['value' => 'p']], 'SECRET' => ['generate' => 'password', 'length' => 32], 'DATABASE_URL' => ['ref' => 'resource.db.internal_url'], 'SHARED' => ['ref' => 'team.SHARED']],
        'storages' => ['data' => ['mount' => '/data'], 'logs' => ['mount' => '/logs', 'host_path' => '/var/log/web']],
        'files' => ['/etc/app.conf' => ['content' => "a=1\n"], '/cache' => ['is_directory' => true]],
        'scheduled_tasks' => ['cleanup' => ['command' => 'clean', 'frequency' => 'daily', 'timeout' => 600]],
        'tags' => ['web', 'store-tag'],
        'secret_manager' => ['token' => 'doppler', 'settings' => ['project' => 'web', 'config' => 'prd']],
        'storage_backups' => ['data' => ['frequency' => 'daily']],
    ] + $image,
    'api' => $git + ['env' => ['CACHE_HOST' => ['ref' => 'resource.cache.host']]],
    'cache' => ['type' => 'redis'] + $on,
    'stack' => ['type' => 'service', 'compose' => $compose, 'services' => ['web' => ['domains' => ['https://stack.example.com']]], 'env' => ['APP_MODE' => ['value' => 'staging']], 'tags' => ['web']] + $on,
    'click' => ['type' => 'clickhouse'] + $on,
];
/** $live with changes. A null removes the resource, and an array replaces the given keys. */
$with = function (array $changes) use ($live): array {
    foreach ($changes as $key => $change) {
        $live[$key] = $change === null ? null : $change + ($live[$key] ?? []);
    }

    return array_filter($live, fn (?array $resource): bool => $resource !== null);
};

/** Records the revision that the job applies in PHP. */
$record = fn (int $link, string $json, array $attributes = [], array $held = [], ?string $creator = null, ?Closure $after = null): Closure => function () use ($link, $json, $attributes, $held, $creator, $after): void {
    $user = $creator === null ? null : User::query()->where('email', $creator)->sole();
    $revision = app(ConfigRevisions::class)->record(EnvironmentConfigLink::query()->findOrFail($link), $json, 'push', str_repeat('c', 40), $user, $held);
    if ($revision->error !== null && ! isset($attributes['status'])) {
        throw new RuntimeException($revision->error);
    }
    DB::table('environment_config_revisions')->where('id', $revision->id)->update(['id' => 900, ...$attributes]);
    if ($after !== null) {
        $after();
    }
};
$normalize = function (array $result): array {
    // Generated passwords and names have a random part.
    $walk = function (mixed $value) use (&$walk): mixed {
        if (is_array($value)) {
            return array_map($walk, $value);
        }
        if (! is_string($value)) {
            return $value;
        }

        $value = preg_replace('/(?<=")(?=[A-Za-z0-9]*[A-Z])[A-Za-z0-9]{16}(?=")/', '<random 16>', $value);

        return preg_replace_callback('/(?<![A-Za-z0-9])(?=[A-Za-z0-9]*[A-Z])(?=[A-Za-z0-9]*[a-z])[A-Za-z0-9]{32,64}(?![A-Za-z0-9])/', fn (array $match): string => '<random '.strlen($match[0]).'>', $value);
    };

    return $walk($result);
};
$token = ['match' => '/access_tokens', 'status' => 201, 'body' => ['token' => 'ghs_secret', 'expires_at' => '2030-01-01T00:00:00Z'], 'headers' => ['Date' => 'Wed, 04 Mar 2026 05:06:07 GMT']];
$found = ['match' => 'https://api.github.com/repos/acme/api', 'body' => ['id' => 77, 'full_name' => 'acme/api']];
$run = fn (Closure $before, array $case = []): array => $case + [
    'job' => ApplyEnvironmentConfigJob::class, 'args' => ['revision' => ['model' => 'EnvironmentConfigRevision', 'id' => 900]], 'outcome' => 'done',
    'before' => $before, 'http' => [$token, $found, ['match' => 'https://gitlab.com/api/v4/projects/', 'body' => ['id' => 78, 'path_with_namespace' => 'acme/api']]], 'normalize' => $normalize,
];
$status = fn (string $status, string ...$text): Closure => function (array $result) use ($status, $text): void {
    $rows = json_encode($result['rows']['environment_config_revisions'] ?? null, JSON_UNESCAPED_SLASHES);
    expect($result['rows']['environment_config_revisions']['changed'][900]['status'][1] ?? null)->toBe($status, $rows);
    if ($text !== []) {
        expect($rows)->toContain(...$text);
    }
};
$create = fn (array $resources, array $case = [], array $more = []): array => $run($record(1, $json($resources, $more)), $case + ['check' => $status('applied')]);
$change = fn (array $changes, array $case = [], array $attributes = ['approved_at' => '2026-03-02 00:00:00'], array $held = []): array => $run($record(2, $json($with($changes)), $attributes, $held), $case + ['check' => $status('applied')]);
$held = [['application_uuid' => 'store-application', 'commit_sha' => str_repeat('d', 40)], ['application_uuid' => 'other-application', 'commit_sha' => null]];

return [
    // These jobs must change nothing.
    'idle' => [
        'ignores a revision that ran',
        'ignores a suspended link',
        'ignores a missing revision',
    ],
    'seed' => function () use ($json, $live): void {
        $f = Fixtures::seed();
        $f->server->update(['ip' => '203.0.113.10']);
        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $pem);
        $key = PrivateKey::factory()->create(['team_id' => $f->team->id, 'name' => 'deploy', 'private_key' => $pem]);
        GithubApp::forceCreate(['id' => 7, 'uuid' => 'store-hub', 'name' => 'hub', 'team_id' => $f->team->id, 'is_public' => false, 'private_key_id' => $key->id, 'app_id' => 1234, 'installation_id' => 99, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com']);
        GitlabApp::forceCreate(['id' => 7, 'uuid' => 'store-lab', 'name' => 'lab', 'team_id' => $f->team->id, 'is_public' => false, 'private_key_id' => $key->id, 'custom_port' => 2222, 'access_token' => 'lab-token', 'refresh_token' => 'refresh', 'client_id' => 'client', 'client_secret' => 'secret', 'expires_at' => now()->addYears(5)->getTimestamp(), 'api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com']);
        $second = Server::factory()->create(['id' => 50, 'uuid' => 'store-second', 'team_id' => $f->team->id, 'name' => 'second', 'user' => 'deploy', 'ip' => '10.0.0.50', 'private_key_id' => $f->server->private_key_id]);
        $second->settings->update(['is_reachable' => true, 'is_usable' => true]);
        $second->standaloneDockers()->firstOrFail()->forceFill(['uuid' => 'second-destination'])->save();
        S3Storage::forceCreate(['uuid' => 'store-bucket', 'name' => 'bucket', 'region' => 'us-east-1', 'key' => 'key', 'secret' => 'secret', 'bucket' => 'bucket', 'endpoint' => 'https://s3.example.com', 'team_id' => $f->team->id, 'is_usable' => true]);
        IntegrationToken::forceCreate(['uuid' => 'store-doppler', 'team_id' => $f->team->id, 'provider' => 'doppler', 'name' => 'doppler', 'token' => 'dp.sa.x', 'capabilities' => ['secrets']]);
        $dns = IntegrationToken::forceCreate(['uuid' => 'store-dns', 'team_id' => $f->team->id, 'provider' => 'cloudflare', 'name' => 'DNS', 'token' => 'dns-secret', 'capabilities' => ['dns'], 'metadata' => ['automatic_dns' => true]]);
        DnsProviderZone::forceCreate(['id' => 1, 'uuid' => 'store-zone', 'integration_token_id' => $dns->id, 'provider_zone_id' => 'cf-zone', 'name' => 'example.com']);
        SharedEnvironmentVariable::create(['key' => 'SHARED', 'value' => 'shared', 'type' => 'team', 'team_id' => $f->team->id]);
        $environment = $f->project->environments()->create(['name' => 'live']);
        $environment->forceFill(['uuid' => 'store-live'])->save();
        foreach ([1 => $f->environment->id, 2 => $environment->id] as $id => $of) {
            EnvironmentConfigLink::forceCreate(['id' => $id, 'uuid' => "store-link-$id", 'environment_id' => $of, 'mode' => 'git', 'repository' => 'acme/shop', 'branch' => 'main', 'file_path' => 'coolify.json', 'webhook_secret' => 'secret',
                'source_type' => GithubApp::class, 'source_id' => 7, 'read_server_id' => $f->server->id, 'destination_type' => $f->destination->getMorphClass(), 'destination_id' => $f->destination->id, 'auto_apply' => true]);
        }
        $revision = app(ConfigRevisions::class)->record(EnvironmentConfigLink::query()->findOrFail(2), $json($live), 'link');
        app(ConfigApplier::class)->apply($revision);
        if ($revision->fresh()->status->value !== 'applied') {
            throw new RuntimeException((string) $revision->fresh()->error);
        }
        ApplicationDeploymentQueue::query()->update(['status' => 'finished']);
    },

    'cases' => [
        // Create
        'creates an application from an image with all children' => $create(['web' => ['domains' => ['https://a.example.com', 'https://b.example.org']] + $live['web'] + ['additional_servers' => [['server' => 'second']], 'limits' => ['memory' => '512m', 'cpus' => '1.5'], 'health_check' => ['enabled' => true, 'path' => '/up'], 'settings' => ['is_gzip_enabled' => false, 'stop_grace_period' => 20]], 'db' => $live['db']], ['check' => $status('applied')]),
        'creates applications from each git source' => $create([
            'public' => $git,
            'hub' => ['source' => ['repository' => 'acme/api', 'branch' => 'main', 'github_app' => 'hub']] + $git,
            'lab' => ['source' => ['repository' => 'acme/api', 'branch' => 'main', 'gitlab_app' => 'lab']] + $git,
            'key' => ['source' => ['repository' => 'git@git.example.com:acme/api.git', 'branch' => 'main', 'deploy_key' => 'deploy']] + $git,
        ]),
        'creates an application with a Dockerfile in the file' => $create(['inline' => ['type' => 'application', 'build' => ['pack' => 'dockerfile', 'dockerfile' => "FROM nginx\nEXPOSE 80\n"], 'ports' => ['exposes' => '80']] + $on]),
        'creates a static site and a Compose application' => $create([
            'site' => ['build' => ['pack' => 'static', 'publish_directory' => '/dist'], 'ports' => ['exposes' => '80'], 'settings' => ['is_static' => true, 'is_spa' => true]] + $git,
            'compose' => ['build' => ['pack' => 'dockercompose', 'compose_location' => '/docker-compose.yml']] + $git,
        ]),
        'creates every kind of database' => $create(array_map(fn (string $type): array => ['type' => $type] + $on, array_combine($kinds = ['postgresql', 'mysql', 'mariadb', 'mongodb', 'redis', 'keydb', 'dragonfly', 'clickhouse', 'sqlite'], $kinds))),
        'creates a database with settings' => $create(['db' => ['credentials' => ['user' => 'shop', 'database' => 'shop'], 'image' => 'postgres:16-alpine', 'config' => ['file' => "max_connections = 50\n"], 'init_scripts' => ['CREATE TABLE a (id int);'], 'public' => ['enabled' => true, 'port' => 15432], 'ssl' => ['enabled' => true, 'mode' => 'require'], 'limits' => ['memory' => '1g'], 'secret_manager' => ['token' => 'doppler', 'settings' => ['project' => 'db', 'config' => 'prd']], 'tags' => ['data']] + $live['db']]),
        'creates a service from a template' => $create(['kuma' => ['type' => 'service', 'template' => 'uptime-kuma'] + $on, 'umami' => ['type' => 'service', 'template' => 'umami', 'services' => ['umami' => ['domains' => ['https://stats.example.com']]]] + $on]),
        'creates a service from a Compose file' => $create(['stack' => ['services' => ['web' => ['domains' => ['https://b.example.com']]]] + $live['stack'] + ['description' => 'All', 'maintenance' => ['enabled' => true], 'scheduled_tasks' => ['ping' => ['command' => 'ping', 'frequency' => 'hourly', 'container' => 'web']]]]),
        'creates resources that use each other' => $create(['app' => $image + ['env' => ['CACHE' => ['ref' => 'resource.cache.internal_url'], 'HOST' => ['ref' => 'resource.cache.host'], 'PORT' => ['ref' => 'resource.cache.port'], 'STACK' => ['ref' => 'resource.other.internal_url']]], 'other' => $image, 'cache' => ['type' => 'redis'] + $on]),
        'creates generated values' => $create(['app' => $image + ['env' => ['A' => ['generate' => 'password'], 'B' => ['generate' => 'password', 'length' => 40, 'preview' => ['value' => 'x']], 'C' => ['generate' => 'uuid']]]]),
        'waits for a required value' => $create(['app' => $image + ['env' => ['TOKEN' => ['required' => true]]], 'db' => ['type' => 'postgresql', 'env' => ['TOKEN' => ['required' => true]]] + $on, 'ok' => $image]),

        // Change
        'changes nothing' => $change([]),
        'changes nothing and deploys the held push' => $run($record(1, $json([]), ['approved_at' => '2026-03-02 00:00:00'], $held), ['check' => $status('applied')]),
        'changes an application' => $change(['web' => ['name' => 'Shop', 'image' => ['name' => 'nginx', 'tag' => '2'], 'domains' => ['https://web.example.com', 'https://new.example.com'], 'redirect' => 'www', 'limits' => ['memory' => '1g']]]),
        'changes the children of an application' => $change(['web' => [
            'env' => ['MODE' => ['value' => 'test', 'literal' => true], 'KEY' => ['value' => 'k'], 'NEW' => ['value' => 'n'], 'SECRET' => ['generate' => 'password', 'length' => 32, 'rotation' => 1]],
            'storages' => ['data' => ['mount' => '/srv'], 'more' => ['mount' => '/more']],
            'files' => ['/etc/app.conf' => ['content' => "a=2\n", 'chmod' => '600'], '/etc/new.conf' => ['content' => 'new']],
            'scheduled_tasks' => ['cleanup' => ['command' => 'clean --all', 'frequency' => 'weekly'], 'report' => ['command' => 'report', 'frequency' => 'daily', 'enabled' => false]],
            'tags' => ['web', 'shop'],
            'secret_manager' => [['name' => 'default', 'token' => 'doppler', 'settings' => ['project' => 'web', 'config' => 'prd']], ['name' => 'urls', 'token' => 'doppler', 'settings' => ['project' => 'urls', 'config' => 'prd']]],
            'storage_backups' => ['data' => ['frequency' => 'weekly', 'enabled' => false]],
        ]]),
        'removes the children of an application' => $change(['web' => $image + ['env' => [], 'storages' => [], 'files' => [], 'scheduled_tasks' => [], 'tags' => [], 'secret_manager' => [], 'storage_backups' => [], 'domains' => []]]),
        'changes only fields that need no deployment' => $change(['web' => ['description' => 'New', 'tags' => ['shop']], 'db' => ['description' => 'Data']]),
        'changes the git source' => $change(['api' => ['source' => ['repository' => 'acme/api', 'branch' => 'next', 'github_app' => 'hub']]]),
        'changes a database' => $change(['db' => ['image' => 'postgres:17-alpine', 'config' => ['file' => 'a = 1'], 'backups' => [['frequency' => 'weekly', 'databases' => 'app', 'retention_local_amount' => 3]], 'env' => ['TZ' => ['value' => 'CET']], 'storages' => []], 'cache' => ['config' => ['file' => 'maxmemory 1gb'], 'ports' => ['mappings' => '6380:6379']]]),
        'changes a service' => $change(['stack' => ['compose' => str_replace("  worker:\n    image: 'busybox:latest'\n    command: 'sleep infinity'\n", '', $compose), 'services' => ['web' => ['domains' => ['https://app.example.com'], 'is_gzip_enabled' => false], 'db' => ['is_public' => true, 'public_port' => 25432]], 'env' => ['APP_MODE' => ['value' => 'x'], 'MORE' => ['value' => 'y']], 'settings' => ['redact_all_env_values_in_logs' => false]]]),
        'updates a stale reference' => $run($record(2, $json($live), ['approved_at' => '2026-03-02 00:00:00'], [], null, fn () => DB::table('standalone_postgresqls')->where('config_key', 'db')->update(['postgres_db' => 'postgres'])), ['check' => $status('applied')]),
        'adds an additional server' => $change(['web' => ['additional_servers' => [['server' => 'second']]]]),
        'moves an application' => $change(['api' => ['server' => 'second']]),
        'moves an application and keeps the old server' => $change(['web' => ['server' => 'second', 'additional_servers' => [['server' => 'store server']]]]),
        'moves a database' => $change(['cache' => ['server' => 'second']]),
        'moves a ClickHouse database' => $change(['click' => ['server' => 'second']]),
        'moves a service' => $change(['stack' => ['server' => 'second']]),
        'renames a resource' => $run($record(2, $json(array_diff_key($live, ['web' => 0]) + ['shop' => $live['web']], ['moved' => [['from' => 'web', 'to' => 'shop']]]), ['approved_at' => '2026-03-02 00:00:00']), ['check' => $status('applied')]),
        'stops managing a resource' => $run($record(2, $json(array_diff_key($live, ['web' => 0]), ['unmanage' => ['web']]), ['approved_at' => '2026-03-02 00:00:00']), ['check' => $status('applied')]),
        'imports a resource' => $run($record(1, $json(['old' => $git], ['environments' => ['production' => ['branch' => 'main', 'import' => [['to' => 'old', 'uuid' => 'store-application']]]]]), ['approved_at' => '2026-03-02 00:00:00']), ['check' => $status('applied')]),
        'fails without access to the repository' => $create(['hub' => ['source' => ['repository' => 'acme/api', 'branch' => 'main', 'github_app' => 'hub']] + $git], ['http' => [$token], 'check' => $status('failed', 'not accessible')]),

        // Remove
        'removes resources and keeps their data' => $change(['web' => null, 'db' => null, 'stack' => null, 'api' => ['env' => []]]),
        'removes resources with their data' => $change(['web' => null, 'cache' => null, 'api' => ['env' => []]], [], ['approved_at' => '2026-03-02 00:00:00', 'delete_data' => '["web"]']),
        'waits for approval of a removal' => $change(['web' => null], ['check' => $status('waiting_approval')], ['status' => 'planned']),
        'leaves resources that the file does not manage' => $create(['cache' => ['type' => 'redis'] + $on]),

        // Fail, hold, and retry
        'fails in the middle and writes nothing' => $run($record(1, $json(['a' => $image, 'b' => ['type' => 'postgresql'] + $on]), [], $held, null, fn () => DB::statement("ALTER TABLE standalone_postgresqls ADD CONSTRAINT no_b CHECK (config_key IS DISTINCT FROM 'b')")), [
            // PHP stores the SQL statement with its values in the reason. Go stores no values.
            'normalize' => function (array $result) use ($normalize): array {
                array_walk_recursive($result, fn (mixed &$value) => $value = is_string($value) ? preg_replace('/(SQLSTATE\[23514\]|The database rejected the change).*$/s', '<database error>', $value) : $value);

                return $normalize($result);
            },
            'check' => $status('failed', '<database error>'),
        ]),
        'fails a file with errors' => $run($record(1, $json(['a' => ['server' => 'gone'] + $image]), ['status' => 'planned'], $held), ['check' => $status('failed')]),
        'fails for a file that is not valid' => $run($record(1, '{"version":2}', ['status' => 'planned'], $held), ['check' => $status('failed')]),
        'plans again after a change in Coolify' => $run($record(2, $json($with(['web' => ['name' => 'Shop']])), [], [], 'store@example.com', fn () => DB::table('applications')->where('config_key', 'web')->update(['description' => 'Changed'])), ['check' => $status('failed', 'Coolify planned again.', '"retry"')]),
        'plans again with the rights of the creator' => $run($record(2, $json($with(['web' => ['name' => 'Shop']])), ['status' => 'planned'], $held, 'store-member@example.com', fn () => DB::table('applications')->where('config_key', 'web')->update(['description' => 'Changed'])), ['check' => $status('failed', 'Coolify planned again.', 'You cannot place resources on this server.')]),
        'plans again and waits for approval' => $run($record(2, $json($with(['web' => null])), ['status' => 'planned', 'approved_at' => '2026-03-02 00:00:00'], [], null, fn () => DB::table('applications')->where('config_key', 'api')->update(['description' => 'Changed'])), ['check' => $status('failed', '"waiting_approval"')]),
        'applies a file again after a part of it exists' => $run($record(1, $json(['a' => $image, 'b' => ['type' => 'postgresql'] + $on, 'c' => $git]), [], $held, null, function () use ($json, $image): void {
            $link = EnvironmentConfigLink::query()->findOrFail(1);
            app(ConfigApplier::class)->apply(app(ConfigRevisions::class)->record($link, $json(['a' => $image]), 'api'));
            $a = Application::query()->where('config_key', 'a')->sole();
            DB::table('applications')->where('id', $a->id)->update(['uuid' => 'store-a', 'custom_labels' => null]);
            ApplicationDeploymentQueue::query()->delete();
            DB::table('environment_config_revisions')->where('id', '<>', 900)->where('link_id', 1)->update(['id' => 800]);
        }), ['check' => $status('failed', 'Coolify planned again.')]),
        'marks an old revision as replaced' => $run($record(1, $json(['a' => $image]), [], $held, null, fn () => EnvironmentConfigRevision::forceCreate(['id' => 901, 'uuid' => 'newer', 'link_id' => 1, 'trigger' => 'push', 'status' => 'applied'])), ['check' => $status('superseded')]),
        'replaces older plans' => $run($record(1, $json(['a' => $image]), [], $held, null, fn () => EnvironmentConfigRevision::forceCreate(['id' => 800, 'uuid' => 'older', 'link_id' => 1, 'trigger' => 'push', 'status' => 'planned', 'held_deployments' => [['application_uuid' => 'store-application', 'commit_sha' => null]]])), ['check' => $status('applied')]),
        'ignores a revision that ran' => $run($record(1, $json(['a' => $image]), ['status' => 'applied'], $held), ['check' => fn (array $result) => expect($result['rows'])->toBe([])->and($result['queued'])->toBe([])]),
        'ignores a suspended link' => $run($record(1, $json(['a' => $image]), [], $held, null, fn () => DB::table('environment_config_links')->update(['suspended_at' => '2026-03-01 00:00:00'])), ['check' => fn (array $result) => expect($result['rows'])->toBe([])]),
        'waits for another apply of the link' => $run($record(1, $json(['a' => $image]), [], $held, null, fn () => Cache::lock('project-config:link:1', 900)->get()), ['check' => fn (array $result) => expect($result['rows'])->toBe([])->and($result['queued'])->toHaveCount(1)]),
        'ignores a missing revision' => $run(fn () => null, ['runtimes' => ['go'], 'check' => fn (array $result) => expect($result['rows'])->toBe([])]),
    ],
];
