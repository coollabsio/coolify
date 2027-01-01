<?php

use Illuminate\Support\Facades\DB;
use Scripts\LaravelGoWrites\ModelMetadata;
use Tests\Support\LaravelGoDatabases;
use Tests\Support\LaravelGoShard;
use Tests\Support\LaravelGoState;
use Tests\Support\LaravelGoStubs\OutsideWorld;
use Tests\Support\LaravelGoWorker;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;
use Tests\Support\LaravelGoWrites\Support\McpReplay;
use Tests\Support\LaravelGoWrites\Support\Patterns;
use Tests\Support\LaravelGoWrites\Support\PhpBehavior;
use Tests\Support\LaravelGoWrites\Support\StopCase;

/*
 * Runs each case file of tests/Support/LaravelGoWrites once in PHP and once in Go, each in its own copy of one seeded
 * database. Every request must give the same response, rows, audit events, queued jobs, cleared caches, SSH commands,
 * and HTTP requests. backend/internal/apiwrite/README.md describes the case files.
 */

beforeEach(function () {
    if (! getenv('LARAVEL_GO_PG_CONTAINER')) {
        $this->markTestSkipped('Run scripts/test-laravel-go-writes.');
    }
    config([
        'app.debug' => false,
        'constants.coolify.self_hosted' => true,
        'api.rate_limit' => 100000,
        'api.failed_request_rate_limit' => 0,
    ]);
    LaravelGoWorker::connect();
});

dataset('write areas', function () {
    $selected = array_filter(explode(',', (string) getenv('LARAVEL_GO_CASES')));
    $files = [];
    foreach (LaravelGoShard::of(glob(dirname(__DIR__).'/Support/LaravelGoWrites/*.php')) as $file) {
        $files[basename($file, '.php')] = [$file];
    }
    if ($unknown = array_diff($selected, array_keys($files))) {
        throw new InvalidArgumentException('Unknown write area: '.implode(', ', $unknown));
    }

    return $selected === [] ? $files : array_intersect_key($files, array_flip($selected));
});

it('changes the same state through the Go API as through the PHP API', function (string $file) {
    $case = require $file;
    ['fixtures' => $fixtures, 'run' => $run, 'runtimes' => $runtimes] = (is_array($case) ? $case : ['run' => $case]) + ['fixtures' => null, 'runtimes' => ['php', 'go']];

    $world = OutsideWorld::start();
    $world->usePhp();
    $databases = [];
    $this->beforeApplicationDestroyed(function () use (&$databases, $world) {
        $world->stop();
        DB::purge('pgsql');
        array_map(LaravelGoDatabases::drop(...), $databases);
    });

    // Factories use random values, so the rows are made once and copied. They are older than each request.
    $this->travelTo('2026-02-01 00:00:00');
    static $base = null, $seed = null;
    if ($base === null) {
        $base = LaravelGoDatabases::clone(LaravelGoDatabases::template());
        LaravelGoDatabases::use($base);
        $seed = serialize(Fixtures::seed());
    }
    $databases[] = $php = LaravelGoDatabases::clone($base);
    LaravelGoDatabases::use($php);
    $f = unserialize($seed);
    if ($fixtures) {
        $fixtures($f);
    }
    if (McpReplay::on()) {
        McpReplay::enable();
    }
    $known = [];
    foreach (LaravelGoState::snapshot() as $rows) {
        array_push($known, ...array_filter(array_column($rows, 'uuid')));
    }
    $f = serialize($f);
    $databases[] = $go = LaravelGoDatabases::clone($php);

    $call = new Calls($this, $world, $known);
    foreach (array_intersect_key(['php' => $php, 'go' => $go], array_flip($runtimes)) as $runtime => $database) {
        LaravelGoDatabases::use($database);
        LaravelGoWorker::connect();
        $copy = unserialize($f);
        $call->start($runtime === 'go', $copy, alone: count($runtimes) === 1);
        try {
            $run($copy, $call);
            $call->finish();
        } catch (StopCase) {
            // The failure is in $call->failures.
        }
        if ($call->failures !== []) {
            break;
        }
    }

    if ($call->failures !== []) {
        $this->fail(implode("\n", array_slice($call->failures, 0, getenv('LARAVEL_GO_SHOW') ? 1000 : 60)));
    }
    expect($call->failures)->toBe([]);
})->with('write areas');

it('has the current model and validation metadata of PHP in Go', function () {
    require_once base_path('scripts/laravel-go-writes-support/ModelMetadata.php');
    LaravelGoDatabases::use(LaravelGoDatabases::template());
    foreach (['models.json' => ModelMetadata::json(), 'patterns.json' => Patterns::json()] as $name => $content) {
        $file = base_path("backend/internal/apiwrite/$name");
        if (getenv('LARAVEL_GO_UPDATE_METADATA')) {
            file_put_contents($file, $content);
        }
        expect($content === file_get_contents($file))->toBeTrue("$name is old. Run scripts/test-laravel-go-writes --update-metadata.");
    }
});

it('records what the PHP validator does for the Go test', function () {
    expect(file_put_contents(getenv('LARAVEL_GO_BEHAVIOR'), json_encode(PhpBehavior::record(), JSON_THROW_ON_ERROR | JSON_PRESERVE_ZERO_FRACTION)))->toBeGreaterThan(0);
});
