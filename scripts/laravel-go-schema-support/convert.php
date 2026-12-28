<?php

/*
 * Writes backend/database/migrations/<name>.go for the PHP migrations without one, and for the names in the arguments:
 * the statements that the migration sends to an empty database, as calls of the schema builder of Laravel Go.
 * scripts/convert-laravel-go-migrations starts it.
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
require __DIR__.'/GoMigration.php';
(require $root.'/bootstrap/app.php')->make(Kernel::class)->bootstrap();

// Times and conditions of the statements, in the form that also holds later.
const NOW = '2001-02-03 04:05:06';
Carbon::setTestNow(NOW);
$portable = fn (string $sql): string => str_replace(NOW, '{now}', $sql);
$repeatable = fn (string $sql): string => preg_replace('/^(alter table "\w+" add column) /', '$1 if not exists ', $sql);

$again = array_slice($argv, 1);
$target = $root.'/backend/database/migrations';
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
Event::listen(MigrationEnded::class, function (MigrationEnded $event) use (&$current, &$statements, &$reasons, $portable, $repeatable, $again, $target): void {
    $source = (new ReflectionClass($event->migration))->getFileName();
    $name = basename($source, '.php');
    $file = $target.'/'.GoMigration::fileName($name);
    // Logic that the statements of an empty database do not show.
    if (preg_match('/\b(foreach|if|catch)\s*\(/', preg_replace('/function down\(\).*?\n    }\n/s', '', file_get_contents($source)))) {
        $reasons['has a condition or a loop'] = true;
    }
    if (isset($reasons['asks the schema'])) {
        $statements = array_map($repeatable, $statements);
    }
    if (! file_exists($file) || in_array($name, $again, true)) {
        $comment = $reasons === [] ? '' : '// CHECK: '.implode(', ', array_keys($reasons))."\n";
        file_put_contents($file, GoMigration::file($name, array_map($portable, $statements), $comment));
        file_put_contents("$target/migrations.go", GoMigration::register(file_get_contents("$target/migrations.go"), $name, $event->migration->withinTransaction));
        echo basename($file).($reasons === [] ? '' : ': check it by hand')."\n";
    }
    [$current, $statements, $reasons] = [null, [], []];
});

exit(Artisan::call('migrate', ['--force' => true]));
