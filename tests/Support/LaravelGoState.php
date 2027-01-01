<?php

namespace Tests\Support;

use Illuminate\Support\Arr;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

/**
 * Compares the rows that a PHP and a Go run write to equal databases.
 */
final class LaravelGoState
{
    /** Columns that authentication changes on each request, in the real time, and the runtime-specific data of a failed job. */
    private const IGNORED = ['personal_access_tokens' => ['last_used_at', 'updated_at'], 'migrations' => ['*'], 'failed_jobs' => ['uuid', 'queue', 'payload', 'exception']];

    /**
     * All rows by table and primary key. Encrypted values are decrypted and JSON is decoded.
     *
     * @return array<string, array<array-key, array<string, mixed>>>
     */
    public static function snapshot(): array
    {
        $tables = array_filter(self::tables(), fn (string $table): bool => (self::IGNORED[$table] ?? []) !== ['*']);
        $sql = implode(' UNION ALL ', array_map(
            fn (string $table): string => "SELECT '$table' AS name, coalesce(json_agg(row_to_json(t)), '[]')::text AS rows FROM \"$table\" t",
            $tables,
        ));
        $snapshot = [];
        foreach (DB::select($sql) as $table) {
            $rows = [];
            foreach (json_decode($table->rows, true, flags: JSON_THROW_ON_ERROR) as $row) {
                $row = array_diff_key($row, array_flip(self::IGNORED[$table->name] ?? []));
                $row = $table->name === 'activity_log' ? self::activity($row) : $row;
                // The path of a new resource has a random ID, so its hash is only checked against the path.
                if ($table->name === 'local_file_volumes' && $row['fs_path_hash'] === hash('sha256', (string) $row['fs_path'])) {
                    $row['fs_path_hash'] = '<hash of fs_path>';
                }
                // Generated labels have the random ID of a new resource.
                if ($table->name === 'applications' && base64_encode((string) base64_decode((string) $row['custom_labels'], true)) === $row['custom_labels']) {
                    $row['custom_labels'] = ['base64' => base64_decode($row['custom_labels'])];
                }
                $rows[$row['id'] ?? json_encode($row)] = array_map(self::readable(...), $row);
            }
            ksort($rows);
            $snapshot[$table->name] = $rows;
        }
        // The steps after a transfer have the order of the applications in the database, which updates change.
        $applications = array_column($snapshot['applications'] ?? [], 'id', 'uuid');
        foreach ($snapshot['servers'] ?? [] as $id => $server) {
            if (isset($server['server_metadata']['transfer']['finish']['items'])) {
                usort($snapshot['servers'][$id]['server_metadata']['transfer']['finish']['items'], fn (array $a, array $b): int => ($applications[$a['subject']] ?? PHP_INT_MAX) <=> ($applications[$b['subject']] ?? PHP_INT_MAX));
            }
        }
        ksort($snapshot);

        return $snapshot;
    }

    /**
     * @param  array<string, array<array-key, array<string, mixed>>>  $before
     * @param  array<string, array<array-key, array<string, mixed>>>  $after
     * @return array<string, array<string, mixed>> only the changed tables; a changed column has [old, new]
     */
    public static function diff(array $before, array $after): array
    {
        $diff = [];
        foreach ($after as $table => $rows) {
            $changed = [];
            foreach (array_intersect_key($rows, $before[$table]) as $key => $row) {
                foreach ($row as $column => $value) {
                    if ($value !== $before[$table][$key][$column]) {
                        $changed[$key][$column] = [$before[$table][$key][$column], $value];
                    }
                }
            }
            $entry = array_filter([
                'added' => array_diff_key($rows, $before[$table]),
                'removed' => array_keys(array_diff_key($before[$table], $rows)),
                'changed' => $changed,
            ]);
            if ($entry !== []) {
                $diff[$table] = $entry;
            }
        }

        return $diff;
    }

    /**
     * Replace the random and real-time parts of a value. A new public ID gets a number by its first appearance, so
     * the same ID in a response, a row, and a queued job still has to match.
     *
     * @param  list<string>  $known  public IDs of the fixtures, which stay as they are
     * @param  array<string, string>  $replace  other generated text => its placeholder
     */
    public static function normalize(mixed $value, array $known = [], array $replace = []): mixed
    {
        $ids = [];
        $now = Carbon::createFromTimestamp(microtime(true));

        return self::walk(self::sorted($value), function (string $text) use (&$ids, $known, $now, $replace): string {
            $text = self::withoutGitPort($replace === [] ? $text : strtr($text, $replace));
            $text = preg_replace_callback('/(?<![A-Za-z0-9])(?:[a-z0-9]{24}|[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})(?![A-Za-z0-9])/', function (array $match) use (&$ids, $known): string {
                if (in_array($match[0], $known, true)) {
                    return $match[0];
                }
                $ids[$match[0]] ??= count($ids) + 1;

                return "<id {$ids[$match[0]]}>";
            }, $text);

            return preg_replace_callback('/\d{4}-\d\d-\d\d[T ]\d\d:\d\d:\d\d(\.\d+)?Z?/', fn (array $match): string => abs(Carbon::parse($match[0], 'UTC')->diffInSeconds($now)) < 3600 ? '<real now>' : $match[0], $text);
        });
    }

    /**
     * An intended difference: PHP gives the SSH port of a repository to the command of git, and Go writes it into the SSH
     * configuration, only for the host of the repository. The Go tests of gitclone check the port.
     */
    private static function withoutGitPort(string $text): string
    {
        $text = preg_replace('/ -p \d+ -o Port=\d+(?= -o LogLevel=ERROR)/', '', $text);
        $text = preg_replace_callback('#[A-Za-z0-9+/]{60,}={0,2}#', function (array $match): string {
            $decoded = (string) base64_decode($match[0]);

            return str_contains($decoded, '/root/.ssh/coolify_git_') ? $decoded : $match[0];
        }, $text);

        return preg_replace('/Host \S+\n    Port \d+\n(?=Host )/', '', $text);
    }

    /**
     * Go runs some seconds after PHP. A time in a text of Go that is at most $seconds later than the time at the same place
     * in PHP becomes the time of PHP. All other times stay as they are, so a wrong fixed time is still a difference. Times
     * that are cut to the minute, also as 17:38 without a date, differ by a minute when a minute ended during the runs.
     */
    public static function alignTimes(mixed $php, mixed $go, int $seconds): mixed
    {
        if (is_string($php) && is_string($go) && $php !== $go) {
            $time = '/\d{4}-\d\d-\d\d[T ]\d\d:\d\d:\d\d/';
            preg_match_all($time, $php, $times);
            $index = 0;
            $minutes = intdiv(time(), 60) - intdiv(time() - $seconds, 60);
            if (preg_match('/^([01]\d|2[0-3]):([0-5]\d)$/D', $php, $from) && preg_match('/^([01]\d|2[0-3]):([0-5]\d)$/D', $go, $to)) {
                $later = (1440 + ($to[1] - $from[1]) * 60 + $to[2] - $from[2]) % 1440;

                return $later <= $minutes ? $php : $go;
            }

            return preg_replace_callback($time, function (array $match) use ($times, &$index, $seconds, $minutes): string {
                $expected = $times[0][$index++] ?? $match[0];
                $later = Carbon::parse($match[0], 'UTC')->getTimestamp() - Carbon::parse($expected, 'UTC')->getTimestamp();

                $wholeMinutes = str_ends_with($expected, ':00') && str_ends_with($match[0], ':00');

                return $later >= 0 && $later <= ($wholeMinutes ? max($seconds, $minutes * 60) : $seconds) ? $expected : $match[0];
            }, $go);
        }
        if (get_debug_type($php) !== get_debug_type($go) || ! is_array($go) && ! $go instanceof \stdClass) {
            return $go;
        }
        $expected = (array) $php;
        $aligned = [];
        foreach ((array) $go as $key => $value) {
            $aligned[$key] = array_key_exists($key, $expected) ? self::alignTimes($expected[$key], $value, $seconds) : $value;
        }

        return is_array($go) ? $aligned : (object) $aligned;
    }

    /**
     * Let both runtimes insert the same IDs, also after a failed insert used up a sequence value in one of them.
     */
    public static function resetSequences(): void
    {
        $sequences = DB::select("SELECT s.relname AS sequence, t.relname AS name, a.attname AS attribute FROM pg_class s
            JOIN pg_depend d ON d.objid = s.oid AND d.deptype IN ('a', 'i') AND d.classid = 'pg_class'::regclass
            JOIN pg_class t ON t.oid = d.refobjid JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = d.refobjsubid
            JOIN pg_namespace n ON n.oid = s.relnamespace WHERE s.relkind = 'S' AND n.nspname = current_schema()");
        DB::select('SELECT '.implode(', ', array_map(
            fn (object $s): string => "setval('\"$s->sequence\"', greatest((SELECT max(\"$s->attribute\") FROM \"$s->name\"), 0) + 1, false)",
            $sequences,
        )));
    }

    /**
     * @return list<string>
     */
    private static function tables(): array
    {
        return array_column(DB::select('SELECT tablename FROM pg_tables WHERE schemaname = current_schema() ORDER BY tablename'), 'tablename');
    }

    /**
     * The properties of a remote process hold its encrypted command and the id of a local process, and each part of
     * its output has a time of the system clock.
     *
     * @param  array<string, mixed>  $row
     * @return array<string, mixed>
     */
    private static function activity(array $row): array
    {
        $row['properties'] = is_array($row['properties']) ? array_map(self::readable(...), $row['properties']) : $row['properties'];
        if (isset($row['properties']['process_id'])) {
            $row['properties']['process_id'] = '<process>';
        }
        // A script of a database import. Its temporary databases have a random suffix.
        if (is_string($command = $row['properties']['command']['encrypted'] ?? null)) {
            $row['properties']['command']['encrypted'] = preg_replace_callback("/^(sudo )?echo '([A-Za-z0-9+\/=]+)' (\| (?:sudo )?base64 -d)/m",
                fn (array $match): string => $match[1].'echo '.preg_replace('/(coolify_restore_(?:new|old)_)[0-9a-f]{32}/', '$1<random>', base64_decode($match[2])).$match[3], $command);
        }
        $row['description'] = preg_replace('/"timestamp":\d+/', '"timestamp":0', $row['description']);

        return $row;
    }

    private static function readable(mixed $value): mixed
    {
        if (! is_string($value)) {
            return $value;
        }
        if (str_starts_with($value, 'eyJpdiI6')) {
            return ['encrypted' => self::readable(Crypt::decryptString($value))];
        }
        // Text columns with a JSON cast. The escaping can differ, the content cannot.
        $json = in_array($value[0] ?? '', ['{', '['], true) ? json_decode($value, true) : null;

        return is_array($json) ? $json : $value;
    }

    private static function sorted(mixed $value): mixed
    {
        if ($value instanceof \stdClass) {
            $value = (array) $value;
            ksort($value);

            return (object) array_map(self::sorted(...), $value);
        }
        if (! is_array($value)) {
            return $value;
        }
        if (Arr::isAssoc($value)) {
            ksort($value);
        }

        return array_map(self::sorted(...), $value);
    }

    private static function walk(mixed $value, \Closure $replace): mixed
    {
        if (is_string($value)) {
            return $replace($value);
        }
        if (! is_array($value) && ! $value instanceof \stdClass) {
            return $value;
        }
        $out = [];
        foreach ((array) $value as $key => $item) {
            $out[is_string($key) ? $replace($key) : $key] = self::walk($item, $replace);
        }

        return is_array($value) ? $out : (object) $out;
    }
}
