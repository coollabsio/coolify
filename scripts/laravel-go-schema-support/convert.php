<?php

/*
 * Writes backend/internal/schema/migrations/<name>.sql for the PHP migrations without one, and for the names in the
 * arguments: the statements that the migration sends to an empty database. scripts/convert-laravel-go-migrations starts it.
 *
 * A migration that reads or changes rows, or asks the schema a question, gets a CHECK line with the reason. A person
 * then finishes the file: the empty database shows only one of its branches and none of its rows.
 */

use Illuminate\Contracts\Console\Kernel;
use Illuminate\Database\Events\MigrationEnded;
use Illuminate\Database\Events\MigrationStarted;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Event;

$root = dirname(__DIR__, 2);
require $root.'/vendor/autoload.php';
(require $root.'/bootstrap/app.php')->make(Kernel::class)->bootstrap();

/** Puts each column and clause of a CREATE TABLE or ALTER TABLE on its own line. */
$format = function (string $sql): string {
    if (! preg_match('/^(create table (?:if not exists )?"\w+" |alter table "\w+" )(.+)$/s', $sql, $parts)) {
        return $sql;
    }
    $isCreate = str_starts_with($sql, 'create');
    $body = $isCreate ? substr($parts[2], 1, -1) : $parts[2];
    $clauses = [''];
    $depth = 0;
    $quoted = false;
    foreach (str_split($body) as $character) {
        $quoted = $character === "'" ? ! $quoted : $quoted;
        $depth += $quoted ? 0 : (int) ($character === '(') - (int) ($character === ')');
        if ($character === ',' && $depth === 0 && ! $quoted) {
            $clauses[] = '';

            continue;
        }
        $clauses[array_key_last($clauses)] .= $character;
    }
    $clauses = array_map(trim(...), $clauses);
    if (count($clauses) === 1 && ! $isCreate) {
        return $sql;
    }
    $lines = "\n    ".implode(",\n    ", $clauses);

    return $isCreate ? "{$parts[1]}({$lines}\n)" : rtrim($parts[1]).$lines;
};

// Times and conditions of the statements, in the form that also holds later.
const NOW = '2001-02-03 04:05:06';
Carbon::setTestNow(NOW);
$portable = fn (string $sql): string => str_replace(NOW, '{now}', $sql);
$repeatable = fn (string $sql): string => preg_replace(
    ['/^(alter table "\w+" add column) /', '/^(create table) /', '/^(create index) /'], '$1 if not exists ', $sql,
);

$again = array_slice($argv, 1);
$target = $root.'/backend/internal/schema/migrations';
$statements = [];
$reasons = [];
$current = null;

Event::listen(MigrationStarted::class, function (MigrationStarted $event) use (&$current): void {
    $current = $event;
});
DB::listen(function ($query) use (&$current, &$statements, &$reasons): void {
    if ($current === null) {
        return;
    }
    // Not toRawSql(), which writes booleans as numbers.
    $bindings = array_map(fn ($value) => $value instanceof DateTimeInterface ? $value->format('Y-m-d H:i:s') : $value, $query->bindings);
    $sql = trim($query->connection->getQueryGrammar()->substituteBindingsIntoRawSql($query->sql, $bindings));
    if (preg_match('/\bpg_(class|catalog|indexes|namespace|attribute|index)\b|information_schema/', $sql)) {
        $reasons['asks the schema'] = true;
    } elseif (preg_match('/^(select|insert|update|delete|with)\b/i', $sql, $verb)) {
        $reasons[strtolower($verb[1]).' of rows'] = true;
        if (strtolower($verb[1]) !== 'select') {
            $statements[] = $sql;
        }
    } else {
        $statements[] = $sql;
    }
});
Event::listen(MigrationEnded::class, function (MigrationEnded $event) use (&$current, &$statements, &$reasons, $format, $portable, $repeatable, $again, $target): void {
    $source = (new ReflectionClass($event->migration))->getFileName();
    $file = $target.'/'.basename($source, '.php').'.sql';
    // Logic that the statements of an empty database do not show.
    if (preg_match('/\b(foreach|if|catch)\s*\(/', preg_replace('/function down\(\).*?\n    }\n/s', '', file_get_contents($source)))) {
        $reasons['has a condition or a loop'] = true;
    }
    if (isset($reasons['asks the schema'])) {
        $statements = array_map($repeatable, $statements);
    }
    if (! file_exists($file) || in_array(basename($file, '.sql'), $again, true)) {
        $header = $reasons === [] ? '' : '-- CHECK: '.implode(', ', array_keys($reasons))."\n";
        $header .= $event->migration->withinTransaction ? '' : "-- no transaction\n";
        file_put_contents($file, $header.implode('', array_map(fn (string $sql): string => $portable($format($sql)).";\n", $statements)));
        echo basename($file).($reasons === [] ? '' : ': check it by hand')."\n";
    }
    [$current, $statements, $reasons] = [null, [], []];
});

exit(Artisan::call('migrate', ['--force' => true]));
