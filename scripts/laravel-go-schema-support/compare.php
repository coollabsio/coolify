<?php

/*
 * php compare.php <database of PHP> <database of Go> <start of the first run, UTC>: compares every row of every table.
 * Values that differ for a good reason must have the same meaning: two encrypted values the same text, two times of
 * the runs, or two new random values. The output counts them for each column, so that nothing passes in silence.
 */

use Illuminate\Contracts\Console\Kernel;
use Illuminate\Support\Facades\Crypt;

$root = dirname(__DIR__, 2);
require $root.'/vendor/autoload.php';
(require $root.'/bootstrap/app.php')->make(Kernel::class)->bootstrap();

[, $php, $go, $start] = $argv;
$connect = function (string $database): PDO {
    $pdo = new PDO(sprintf('pgsql:host=%s;port=%s;dbname=%s', getenv('DB_HOST'), getenv('DB_PORT'), $database), getenv('DB_USERNAME'), getenv('DB_PASSWORD'));
    $pdo->setAttribute(PDO::ATTR_STRINGIFY_FETCHES, true);

    return $pdo;
};
$databases = [$connect($php), $connect($go)];

/** The random values of the migrations: UUIDs of new rows, webhook secrets, and the minute of the update check. */
const RANDOM = [
    '/\.uuid$/' => '/^[a-z0-9]{24}$/',
    '/^applications\.manual_webhook_secret_/' => '/^[A-Za-z0-9]{40}$/',
    '/^instance_settings\.(auto_update|update_check)_frequency$/' => '/^\d+ [\d*\/]+ \* \* \*$/',
];
$plain = function (?string $value): ?string {
    try {
        return Crypt::decryptString((string) $value);
    } catch (Throwable) {
        return null;
    }
};
$reason = function (string $column, ?string $a, ?string $b) use ($plain, $start): ?string {
    if ($a === null || $b === null) {
        return null;
    }
    if (preg_match('/^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d(\+00)?$/', $a) && preg_match('/^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d(\+00)?$/', $b) && min($a, $b) >= $start) {
        return 'time of the run';
    }
    [$first, $second] = [$plain($a), $plain($b)];
    if ($first !== null && $first === $second) {
        return 'same encrypted text';
    }
    foreach (RANDOM as $name => $form) {
        if (preg_match($name, $column) && preg_match($form, $first ?? $a) && preg_match($form, $second ?? $b)) {
            return 'random';
        }
    }

    return null;
};

$tables = $databases[0]->query("SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY tablename")->fetchAll(PDO::FETCH_COLUMN);
$rows = 0;
$allowed = [];
$errors = [];
foreach ($tables as $table) {
    $lists = array_map(function (PDO $pdo) use ($table): array {
        $list = $pdo->query("SELECT * FROM \"$table\"")->fetchAll(PDO::FETCH_ASSOC);
        $key = 'id';
        // PHP creates these rows for the teams in no fixed order, so only the team identifies a row.
        if (str_ends_with($table, '_notification_settings')) {
            $key = 'team_id';
            $list = array_map(fn (array $row): array => array_diff_key($row, ['id' => 0]), $list);
        }
        usort($list, fn (array $a, array $b): int => isset($a[$key]) ? strnatcmp($a[$key], $b[$key]) : strcmp(json_encode($a), json_encode($b)));

        return $list;
    }, $databases);
    if (count($lists[0]) !== count($lists[1])) {
        $errors["$table: PHP has ".count($lists[0]).' rows, Go has '.count($lists[1])] = 1;

        continue;
    }
    foreach ($lists[0] as $i => $row) {
        $rows++;
        foreach ($row as $column => $value) {
            $other = $lists[1][$i][$column] ?? null;
            if ($value === $other) {
                continue;
            }
            $why = $reason("$table.$column", $value, $other);
            if ($why !== null) {
                $allowed[$why]["$table.$column"] = ($allowed[$why]["$table.$column"] ?? 0) + 1;
            } else {
                $key = "$table.$column";
                $errors[$key] ??= sprintf('row %s: PHP %s, Go %s', $row['id'] ?? $i, json_encode($plain($value) ?? $value), json_encode($plain($other) ?? $other));
            }
        }
    }
}
echo '  '.count($tables)." tables, $rows rows\n";
foreach ($allowed as $why => $columns) {
    if (getenv('VERBOSE')) {
        ksort($columns);
        echo "  $why: ".implode(', ', array_map(fn (string $column, int $count): string => "$column ($count)", array_keys($columns), $columns))."\n";
    } else {
        echo "  $why: ".array_sum($columns).' values in '.count($columns)." columns\n";
    }
}
foreach ($errors as $column => $message) {
    echo "  DIFFERENT $column".($message === 1 ? '' : ": $message")."\n";
}
exit($errors === [] ? 0 : 1);
