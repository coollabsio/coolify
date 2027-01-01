<?php

/**
 * Golden comparison of decision 0043 (roadmap L24): each Compose file goes through the PHP path
 * (NodeStackCompose::parse, then unavailableReason and NodeStackComposeMapper::services) and
 * through the compose-go path (compose-parse, then the same availability check and mapper on the
 * normalized project). It reports, per file, equal, differs (with the fields), or error.
 *
 * Usage: php tools/compose-parse/compare.php <compose-parse binary> <report.json> [--no-defaults]
 *
 * By default compose-go gets the stack variables and the `${VAR:-default}` defaults of every
 * service (NodeStackComposeMapper::defaults()), as the mapper uses them. --no-defaults sends only
 * the stack variables.
 */

use App\Services\NodeStack\NodeStackCompose;
use App\Services\NodeStack\NodeStackComposeMapper;
use Illuminate\Contracts\Console\Kernel;

$root = dirname(__DIR__, 2);
require $root.'/vendor/autoload.php';
$app = require $root.'/bootstrap/app.php';
$app->make(Kernel::class)->bootstrap();

[$binary, $reportPath] = [$argv[1] ?? '', $argv[2] ?? ''];
if (! is_executable($binary) || $reportPath === '') {
    fwrite(STDERR, "Usage: php compare.php <compose-parse binary> <report.json>\n");
    exit(2);
}

/** Invalid files: the error texts of both paths are compared. */
$invalid = [
    'invalid:yaml-syntax' => "services:\n  web:\n    image: nginx\n    environment: [unclosed\n",
    'invalid:no-services' => "volumes:\n  data: {}\n",
    'invalid:empty-services' => "services: {}\n",
    'invalid:service-not-map' => "services:\n  web: nginx\n",
    'invalid:unknown-key' => "services:\n  web:\n    image: nginx\n    imagee: typo\n",
    'invalid:ports-type' => "services:\n  web:\n    image: nginx\n    ports: 80\n",
    'invalid:depends-on-undefined' => "services:\n  web:\n    image: nginx\n    depends_on: [db]\n",
    'invalid:depends-on-cycle' => "services:\n  a:\n    image: nginx\n    depends_on: [b]\n  b:\n    image: nginx\n    depends_on: [a]\n",
    'invalid:required-variable' => "services:\n  web:\n    image: nginx\n    environment:\n      - A=\${MISSING:?MISSING must be set}\n",
    'invalid:bad-interpolation' => "services:\n  web:\n    image: nginx\n    environment:\n      - A=\${MISSING\n",
    'invalid:no-image' => "services:\n  web:\n    environment:\n      - A=1\n",
    'invalid:duplicate-key' => "services:\n  web:\n    image: nginx\n    image: redis\n",
];

$files = [];
foreach ([...glob($root.'/templates/compose/*.yaml'), ...glob($root.'/templates/compose/*.yml'), ...glob($root.'/tests/Fixtures/parser/*.yaml')] as $path) {
    $files[str_replace($root.'/', '', $path)] = file_get_contents($path);
}
$files += $invalid;

/**
 * The mapper interpolates the values again; `$$` keeps a `$` that compose-go already resolved.
 * The mapper does not interpolate the Coolify `content:` of a file mount, so it stays as it is.
 */
function escapeDollars(mixed $value): mixed
{
    if (is_string($value)) {
        return str_replace('$', '$$', $value);
    }
    if (! is_array($value)) {
        return $value;
    }
    foreach ($value as $key => $item) {
        $value[$key] = $key === 'content' ? $item : escapeDollars($item);
    }

    return $value;
}

/** The value with every map and list sorted, to find differences of order only. */
function sorted(mixed $value): mixed
{
    if (! is_array($value)) {
        return $value;
    }
    $value = array_map(sorted(...), $value);
    if (array_is_list($value)) {
        usort($value, fn ($a, $b): int => strcmp(json_encode($a), json_encode($b)));
    } else {
        ksort($value);
    }

    return $value;
}

/** @return array{error?: string, refusal?: string, services?: array<string, array<string, mixed>>} */
function mapped(array $yaml, array $variables): array
{
    $reason = NodeStackCompose::unavailableReason($yaml, true, null, true, true, true, true, true);
    if ($reason !== null) {
        return ['refusal' => $reason];
    }
    try {
        $services = [];
        foreach (NodeStackComposeMapper::services($yaml, $variables) as $service) {
            $services[$service['service']] = $service;
        }
        ksort($services);

        return ['services' => $services];
    } catch (Throwable $exception) {
        return ['refusal' => $exception->getMessage()];
    }
}

function compose_go(string $binary, string $compose, array $environment): array
{
    $process = proc_open([$binary], [0 => ['pipe', 'r'], 1 => ['pipe', 'w'], 2 => ['pipe', 'w']], $pipes);
    fwrite($pipes[0], json_encode(['compose' => $compose, 'environment' => (object) $environment]));
    fclose($pipes[0]);
    $stdout = stream_get_contents($pipes[1]);
    $stderr = stream_get_contents($pipes[2]);
    proc_close($process);
    $result = json_decode($stdout, true);

    return is_array($result) ? $result : ['errors' => ['compose-parse failed: '.trim($stderr)]];
}

/** @return list<string> The fields that differ, as `service.field` or `services`. */
function differences(array $php, array $go): array
{
    $fields = [];
    if (array_keys($php) !== array_keys($go)) {
        $fields[] = 'services (php: '.implode(',', array_keys($php)).'; go: '.implode(',', array_keys($go)).')';
    }
    foreach (array_intersect_key($php, $go) as $name => $service) {
        foreach (array_unique([...array_keys($service), ...array_keys($go[$name])]) as $field) {
            if (json_encode($service[$field] ?? null) !== json_encode($go[$name][$field] ?? null)) {
                $fields[] = "{$name}.{$field}";
            }
        }
    }

    return $fields;
}

$report = [];
foreach ($files as $name => $compose) {
    $row = ['file' => $name, 'bytes' => strlen($compose)];
    $phpStart = hrtime(true);
    try {
        $yaml = NodeStackCompose::parse($compose);
        $variables = NodeStackComposeMapper::variables($yaml, [], 'golden', 'example.test', 'https');
        $php = mapped($yaml, $variables);
        $environment = in_array('--no-defaults', $argv, true) ? $variables : $variables + NodeStackComposeMapper::defaults($yaml);
    } catch (Throwable $exception) {
        $php = ['error' => $exception->getMessage()];
        $environment = [];
    }
    $row['php_ms'] = round((hrtime(true) - $phpStart) / 1e6, 2);

    $goStart = hrtime(true);
    $result = compose_go($binary, $compose, $environment);
    $row['go_process_ms'] = round((hrtime(true) - $goStart) / 1e6, 2);
    $row['go_parse_ms'] = round(($result['parse_us'] ?? 0) / 1000, 2);
    $row['go_warnings'] = $result['warnings'] ?? [];
    if (isset($result['errors'])) {
        $go = ['error' => implode('; ', $result['errors'])];
    } elseif (! is_array($result['project']['services'] ?? null) || $result['project']['services'] === []) {
        $go = ['error' => 'The Compose file has no services.'];
    } else {
        $go = mapped(escapeDollars($result['project']), $variables ?? []);
    }

    $row['php'] = isset($php['services']) ? 'mapped' : (isset($php['refusal']) ? 'refusal: '.$php['refusal'] : 'error: '.$php['error']);
    $row['go'] = isset($go['services']) ? 'mapped' : (isset($go['refusal']) ? 'refusal: '.$go['refusal'] : 'error: '.$go['error']);
    if (isset($php['services'], $go['services'])) {
        $all = differences($php['services'], $go['services']);
        $row['fields'] = differences(sorted($php['services']), sorted($go['services']));
        $row['order_fields'] = array_values(array_diff($all, $row['fields']));
        $row['result'] = $all === [] ? 'equal' : ($row['fields'] === [] ? 'differs in order only' : 'differs');
        foreach ($all as $field) {
            [$service, $key] = array_pad(explode('.', $field, 2), 2, null);
            if ($key !== null) {
                $row['values'][$field] = ['php' => $php['services'][$service][$key] ?? null, 'go' => $go['services'][$service][$key] ?? null];
            }
        }
    } elseif ($row['php'] === $row['go']) {
        $row['result'] = 'equal';
    } elseif (! isset($php['services']) && ! isset($go['services'])) {
        $row['result'] = 'both refuse, other text';
    } else {
        $row['result'] = isset($go['error']) ? 'error' : 'differs';
    }
    $report[] = $row;
}

file_put_contents($reportPath, json_encode($report, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE));

/** One table row for each file that is not equal; equal files are only counted. */
$cell = fn (string $text): string => str_replace(['|', "\n"], ['\\|', ' '], mb_strimwidth($text, 0, 220, '…'));
$markdown = "| File | Result | Fields or texts |\n| --- | --- | --- |\n";
foreach ($report as $row) {
    if ($row['result'] === 'equal') {
        continue;
    }
    $detail = match ($row['result']) {
        'differs', 'differs in order only' => implode(', ', [...($row['fields'] ?? []), ...array_map(fn (string $field): string => "{$field} (order)", $row['order_fields'] ?? [])]) ?: "PHP: {$row['php']}; compose-go: {$row['go']}",
        default => "PHP: {$row['php']}<br>compose-go: {$row['go']}",
    };
    $markdown .= "| `{$row['file']}` | {$row['result']} | {$cell($detail)} |\n";
}
file_put_contents(preg_replace('/\.json$/', '', $reportPath).'.md', $markdown);
$counts = array_count_values(array_column($report, 'result'));
ksort($counts);
foreach ($counts as $result => $count) {
    echo str_pad($result, 26).$count.PHP_EOL;
}
