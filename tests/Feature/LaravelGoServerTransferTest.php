<?php

use App\Models\Application;
use App\Models\GithubApp;
use App\Models\ImageScanIgnore;
use App\Models\ImageScanPolicy;
use App\Models\LocalPersistentVolume;
use App\Models\ProxyConfigurationVersion;
use App\Models\ResourceLink;
use App\Models\S3Storage;
use App\Models\ScheduledVolumeBackup;
use App\Models\Server;
use App\Models\ServiceDatabase;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Services\ServerTransfer\ServerTransferCoverage;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;
use Illuminate\Support\Str;
use Tests\Support\LaravelGoDatabases;
use Tests\Support\LaravelGoTransfer\Decisions;
use Tests\Support\LaravelGoTransfer\Instances;
use Tests\Support\ServerTransferFixture;
use Tests\Support\ServerTransferSnapshot;
use Tests\TestCase;

/*
 * Moves a server with a record of every transferred model between two instances with their own APP_KEY. PHP and Go
 * must write the same bundle, and the target must get the same rows from each combination of the two.
 */

const TRANSFER_TIME = '2026-03-04 05:06:07';

/** A server with every transferred model, and records that only make a warning. */
function transferSource(): Server
{
    $server = ServerTransferFixture::seed();
    ServerTransferFixture::fuzz();
    $team = ['team_id' => $server->team_id];
    $application = Application::query()->orderBy('id')->firstOrFail();
    // The end on another server stays, so its link stays.
    $elsewhere = ServerTransferFixture::record(StandalonePostgresql::class, ['environment_id' => $application->environment_id, 'destination_id' => 0, 'destination_type' => $application->destination_type]);
    ServerTransferFixture::record(ResourceLink::class, ['environment_id' => $application->environment_id,
        'source_type' => $application->getMorphClass(), 'source_id' => $application->id, 'target_type' => $elsewhere->getMorphClass(), 'target_id' => $elsewhere->id]);
    ServerTransferFixture::record(ImageScanIgnore::class, [...$team, 'vulnerability_id' => 'CVE-2024-2']);
    ServerTransferFixture::record(ImageScanPolicy::class, ['scope_type' => Team::class, 'scope_id' => $server->team_id, 'gate_mode' => 'on', 'count_medium' => true]);
    ServerTransferFixture::record(ProxyConfigurationVersion::class, ['server_id' => $server->id]);
    $shared = ServerTransferFixture::record(GithubApp::class, [...$team, 'is_system_wide' => true]);
    Application::factory()->create([...$application->only(['environment_id', 'destination_id', 'destination_type']), 'source_type' => GithubApp::class, 'source_id' => $shared->id]);
    Application::factory()->create([...$application->only(['environment_id', 'destination_id', 'destination_type']), 'git_repository' => 'https://git.example.com/manual']);

    return $server;
}

function transferInstances(TestCase $test, ?Closure $prepare = null): Instances
{
    $test->travelTo(TRANSFER_TIME);
    $instances = Instances::start($test, transferSource(...), $prepare);
    (fn () => $this->beforeApplicationDestroyed($instances->stop(...)))->call($test);

    return $instances;
}

it('writes the transfer decisions', function () {
    LaravelGoDatabases::use(LaravelGoDatabases::template());
    Decisions::write();
    expect(Decisions::ported())->toBe(Decisions::current());
})->skip(! getenv('LARAVEL_GO_UPDATE_DECISIONS'), 'Run scripts/test-laravel-go-transfer --update-decisions.');

it('exports the same bundle in Go as in PHP, with every transferred column', function () {
    $instances = transferInstances($this);
    $php = $instances->export('php');
    $go = $instances->export('go');

    $differences = [];
    $compare = function (mixed $expected, mixed $actual, string $path) use (&$compare, &$differences): void {
        if (is_array($expected) && is_array($actual) && array_is_list($expected) === array_is_list($actual)) {
            foreach (array_unique([...array_keys($expected), ...array_keys($actual)]) as $key) {
                $compare(array_key_exists($key, $expected) ? $expected[$key] : '<missing>', array_key_exists($key, $actual) ? $actual[$key] : '<missing>', "$path.$key");
            }
        } elseif ($expected !== $actual) {
            $differences[] = "$path: ".json_encode($expected).' => '.json_encode($actual);
        }
    };
    $compare(Arr::except($php, 'export_id'), Arr::except($go, 'export_id'), '');
    expect($differences)->toBe([])->and($go['export_id'])->toMatch('/^[a-z0-9]{24}$/');

    foreach (ServerTransferCoverage::TRANSFERRED as $class => $paths) {
        ['keys' => $keys, 'records' => $records] = ServerTransferFixture::bundleKeys($go, $paths, $class);
        $left = [...ServerTransferCoverage::ALWAYS_NOT_EXPORTED, ...array_keys(ServerTransferCoverage::NOT_EXPORTED_COLUMNS[$class] ?? [])];
        expect($records)->toBeGreaterThan(0, "Go exports no $class.")
            ->and(array_values(array_diff(Schema::getColumnListing((new $class)->getTable()), $keys, $left)))->toBe([], "Go does not export these columns of $class.");
    }
})->skip(! getenv('LARAVEL_GO_COOLIFY'), 'Run scripts/test-laravel-go-transfer.');

it('exports the volume backups of the databases of a Docker Compose application', function () {
    $this->travelTo(TRANSFER_TIME);
    $instances = Instances::start($this, function (): Server {
        $server = transferSource();
        $team = ['team_id' => $server->team_id];
        $database = ServerTransferFixture::record(ServiceDatabase::class, ['uuid' => 'compose-db', 'application_id' => Application::query()->orderBy('id')->firstOrFail()->id, 'service_id' => null]);
        $volume = ServerTransferFixture::record(LocalPersistentVolume::class, ['uuid' => 'compose-volume', 'resource_type' => $database->getMorphClass(), 'resource_id' => $database->id]);
        $storage = ServerTransferFixture::record(S3Storage::class, [...$team, 'uuid' => 'compose-s3']);
        ServerTransferFixture::record(ScheduledVolumeBackup::class, [...$team, 'uuid' => 'compose-backup', 'backupable_type' => $volume->getMorphClass(), 'backupable_id' => $volume->id, 's3_storage_id' => $storage->id]);

        return $server;
    });
    $this->beforeApplicationDestroyed($instances->stop(...));
    $bundle = $instances->export('go');
    expect(array_column($bundle['volume_backups'], 'backupable_uuid', 'uuid'))->toHaveKey('compose-backup', 'compose-volume')
        ->and(array_column($bundle['s3_storages'], 'uuid'))->toContain('compose-s3');
})->skip(! getenv('LARAVEL_GO_COOLIFY'), 'Run scripts/test-laravel-go-transfer.');

it('gives the target the same rows for each combination of PHP and Go', function () {
    $instances = transferInstances($this);
    $source = $instances->snapshot();
    $random = function (array $rows, string $exportId) use ($instances): array {
        foreach ([ImageScanPolicy::class, ImageScanIgnore::class] as $class) {
            $rows[$class] = array_map(fn (array $row): array => ['uuid' => '<random>'] + $row, $rows[$class]);
        }
        // The steps have the order of the rows in the database.
        $finish = &$rows[Server::class][$instances->server]['server_metadata']['transfer']['finish'];
        $finish['items'] = array_values(Arr::sort($finish['items'], 'key'));
        array_walk_recursive($rows, function (mixed &$value, int|string $key) use ($exportId) {
            $value = match (true) {
                $value === $exportId => '<export>',
                in_array($key, ['claim_id', 'sentinel_token'], true) && filled($value) => '<random>',
                default => $value,
            };
        });

        return $rows;
    };
    $changedOnPurpose = [
        'last_online_at' => 'The import sets the status, which sets the time.',
        'GithubRunnerConfig.is_enabled' => 'The target disables the runners until the user enables them.',
        'ServerSetting.ssh_host_key_source' => 'The import marks a moved host key as transfer.',
        'LocalFileVolume.compose_status' => 'The import keeps only a known Compose status, and the fixture has a random one.',
        'S3Storage.is_usable' => 'The target tests the storage connection before it uses the storage.',
        'Application.publish_directory' => 'The model reads no directory as /, and saves it like this.',
        'Application.status' => 'The model reads exited as exited:unhealthy, and saves it like this.',
    ];
    $expected = null;
    foreach (['php', 'go'] as $exporter) {
        $bundle = $instances->export($exporter);
        foreach (['php', 'go'] as $importer) {
            $run = "$exporter to $importer";
            $response = $instances->import($importer, $bundle);
            expect($response['status'])->toBe(201, "$run: ".json_encode($response['body']))
                ->and($response['body']['claimed'])->toBeTrue("$run: ".json_encode($response['body']['warnings']));
            $rows = ServerTransferSnapshot::take($instances->server);
            expect(ServerTransferSnapshot::diff($source, $rows, $changedOnPurpose)['unexplained'])->toBe([], $run);
            $actual = json_decode(json_encode($random([...$rows, 'response' => Arr::except($response['body'], 'log')], $bundle['export_id'])), true);
            $expected ??= $actual;
            [$before, $after] = [Arr::dot($expected), Arr::dot($actual)];
            $changed = [];
            foreach (array_keys($before + $after) as $path) {
                if (($before[$path] ?? null) !== ($after[$path] ?? null)) {
                    $changed[] = "$path: ".json_encode($before[$path] ?? null).' => '.json_encode($after[$path] ?? null);
                }
            }
            expect($changed)->toBe([], $run);
        }
    }
})->skip(! getenv('LARAVEL_GO_COOLIFY'), 'Run scripts/test-laravel-go-transfer.');

it('keeps nothing of an import that stops on a database error, and does not show its values in Go', function () {
    $instances = transferInstances($this);
    $bundle = $instances->export('php');
    data_set($bundle, 'volume_backups.0.timeout', 'store-secret');
    foreach (['php', 'go'] as $importer) {
        $response = $instances->import($importer, $bundle);
        expect($response['status'])->toBe(422, $importer)
            ->and(DB::table('servers')->count())->toBe(0, $importer)
            ->and(DB::table('private_keys')->count())->toBe(0, $importer)
            ->and(DB::table('projects')->count())->toBe(0, $importer);
    }
    expect($response['body']['message'])->toBe('an internal error occurred')
        ->and(json_encode($response))->not->toContain('store-secret');
    data_set($bundle, 'volume_backups.0.timeout', 60);
    expect($instances->send('go', ['bundle' => $bundle])['status'])->toBe(201);
})->skip(! getenv('LARAVEL_GO_COOLIFY'), 'Run scripts/test-laravel-go-transfer.');

it('refuses imported values that the forms and the API refuse', function () {
    $instances = transferInstances($this);
    $bundle = $instances->export('php');
    $environment = 'projects.0.environments.0';
    $application = "$environment.applications.0";
    $service = "$environment.services.0";
    $database = fn (string $type): string => "$environment.databases.".array_search($type, array_column(data_get($bundle, "$environment.databases"), 'type'), true);
    $cases = [
        "$application.attributes.custom_docker_run_options" => '--privileged; id', "$application.attributes.custom_docker_build_options" => '--secret id=a',
        "$application.attributes.docker_registry_image_name" => 'app$(id)', "$application.attributes.docker_registry_image_tag" => '1;id', "$application.attributes.git_branch" => 'main;id',
        "$application.attributes.git_repository" => "https://git.example.com/a';id;'", "$application.attributes.git_commit_sha" => '--upload-pack=id', "$application.attributes.build_pack" => 'none',
        "$application.attributes.base_directory" => '/a;id', "$application.attributes.publish_directory" => '/$(id)', "$application.attributes.dockerfile_location" => '/a;id', "$application.attributes.dockerfile_target_build" => 'a b',
        "$application.attributes.docker_compose_custom_build_command" => 'docker compose build; id', "$application.attributes.pre_deployment_command_container" => 'a;id', "$application.attributes.ports_mappings" => '80:80;id',
        "$application.attributes.health_check_host" => 'a;id', "$application.attributes.health_check_command" => 'a | id', "$application.attributes.limits_cpus" => 'x', "$application.attributes.ip_allowlist" => 'x',
        "$application.settings.custom_internal_name" => 'a;id', "$application.settings.custom_container_name_prefix" => 'a;id', "$application.settings.gpu_options" => 'a', "$application.settings.traefik_certificate_resolver" => 'a`b',
        "$application.previews.0.docker_registry_image_tag" => '1;id', "$application.previews.0.approved_commit" => 'a;id', "$application.persistent_storages.0.name" => 'a;id',
        "$service.attributes.docker_compose_raw" => "services:\n  a:\n    image: a\n    volumes: ['/\$(id):/a']\n", "$service.applications.0.attributes.redirect" => 'x',
        $database('StandaloneRedis').'.attributes.image' => 'a;id', $database('StandaloneRedis').'.attributes.limits_cpuset' => 'x', $database('StandaloneSqlite').'.attributes.sqlite_databases' => '../a.db',
        $database('StandalonePostgresql').'.attributes.init_scripts.0.filename' => '../a.sql', $database('StandalonePostgresql').'.attributes.ssl_mode' => 'none',
        'server.settings.wildcard_domain' => 'x', 'server.settings.server_timezone' => 'x;id', 'server.settings.traefik_certificate_resolver' => 'a`b', 'server.settings.logdrain_config.axiom.api_key' => "a\nb", 'server.proxy.type' => 'x', 'github_apps.0.custom_port' => 'x',
    ];
    foreach ($cases as $path => $value) {
        expect(Arr::has($bundle, Str::beforeLast($path, '.')))->toBeTrue($path);
        $changed = $bundle;
        data_set($changed, $path, $value);
        $response = $instances->import('go', $changed);
        expect($response['status'])->toBe(422, "$path: ".json_encode($response['body']))
            ->and(json_encode($response['body']))->toContain($path)->and(DB::table('servers')->count())->toBe(0);
    }
    // These values can be older than the rules. The forms keep them too.
    $old = $bundle;
    data_set($old, "$application.attributes.install_command", 'npm ci || true; id');
    data_set($old, $database('StandaloneRedis').'.attributes.redis_password', "a'b$");
    $response = $instances->import('go', $old);
    expect($response['status'])->toBe(201, json_encode($response['body']));
})->skip(! getenv('LARAVEL_GO_COOLIFY'), 'Run scripts/test-laravel-go-transfer.');

it('imports a server with the values of new and empty fields', function (?string $empty) {
    $this->travelTo(TRANSFER_TIME);
    $instances = Instances::start($this, function () use ($empty): Server {
        $server = transferSource();
        foreach (['server_settings', 'applications', 'application_settings', 'standalone_postgresqls', 'standalone_redis', 'standalone_sqlites'] as $table) {
            DB::table($table)->update(collect(Schema::getColumns($table))
                ->reject(fn (array $column): bool => preg_match('/(^|_)(id|uuid|type|at|config|domains|raw|key)$|^(name|fqdn|status)$|secret|password|token|_conf$|_frequency$/', $column['name']) === 1 || ! $column['nullable'] && $column['default'] === null)
                ->mapWithKeys(fn (array $column): array => [$column['name'] => DB::raw($column['default'] ?? ($empty !== null && in_array($column['type_name'], ['varchar', 'text'], true) ? "'$empty'" : 'NULL'))])->all());
        }

        return $server;
    });
    $this->beforeApplicationDestroyed($instances->stop(...));
    $response = $instances->import('go', $instances->export('go'));
    expect($response['status'])->toBe(201, json_encode($response['body'], JSON_PRETTY_PRINT));
})->with(['no value' => [null], 'an empty text' => ['']])->skip(! getenv('LARAVEL_GO_COOLIFY'), 'Run scripts/test-laravel-go-transfer.');
