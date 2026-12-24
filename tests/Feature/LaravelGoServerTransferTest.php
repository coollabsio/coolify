<?php

use App\Models\Application;
use App\Models\GithubApp;
use App\Models\ImageScanIgnore;
use App\Models\ImageScanPolicy;
use App\Models\ProxyConfigurationVersion;
use App\Models\ResourceLink;
use App\Models\Server;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Services\ServerTransfer\ServerTransferCoverage;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Schema;
use Tests\Support\LaravelGoDatabases;
use Tests\Support\LaravelGoTransfer\Decisions;
use Tests\Support\LaravelGoTransfer\Instances;
use Tests\Support\ServerTransferFixture;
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
})->skip(! getenv('LARAVEL_GO_WORKER'), 'Run scripts/test-laravel-go-transfer.');
