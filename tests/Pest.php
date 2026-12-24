<?php

use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\Server;
use Illuminate\Foundation\Testing\LazilyRefreshDatabase;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Once;
use Livewire\Features\SupportTesting\Testable;
use Tests\TestCase;

/*
|--------------------------------------------------------------------------
| Test Case
|--------------------------------------------------------------------------
|
| The closure you provide to your test functions is always bound to a specific PHPUnit test
| case class. By default, that class is "PHPUnit\Framework\TestCase". Of course, you may
| need to change it using the "uses()" function to bind a different classes or traits.
|
*/
// Host-side runs share storage/ with the dev container. Never write test SSH keys into the real key
// directory, because root-owned files there make it unwritable for php-fpm.
uses(TestCase::class)
    ->beforeEach(fn () => Storage::fake('ssh-keys'))
    ->in('Feature', 'v4/Feature', 'v4/Browser', 'v5/Browser');

/*
|--------------------------------------------------------------------------
| Shared Helpers
|--------------------------------------------------------------------------
|
| Helper functions shared across multiple test files.
|
*/

require_once __DIR__.'/Support/BrowserTestHelpers.php';
require_once __DIR__.'/Support/ManagedDnsTestHelpers.php';
require_once __DIR__.'/Support/StripeTestHelpers.php';
require_once __DIR__.'/Support/RemoteProcessTestHelpers.php';
require_once __DIR__.'/Support/ImageRegistryTestHelpers.php';
require_once __DIR__.'/Support/ProjectConfigTestHelpers.php';

/**
 * Trigger the deferred mount of a #[Lazy] Livewire component the way the browser would
 * via its x-intersect `__lazyLoad(...)` call, so assertions can run against the real
 * (post-mount) render instead of the placeholder.
 */
function loadLazy(Testable $component): Testable
{
    preg_match('/__lazyLoad\(&#039;([^&]+)&#039;\)/', $component->html(), $matches);

    if (empty($matches)) {
        // No trigger means the component isn't lazy (or the placeholder markup changed).
        // Fail loudly rather than silently asserting against the un-mounted placeholder,
        // which would turn a lazy-load regression into a false-positive pass.
        throw new RuntimeException('loadLazy: no __lazyLoad trigger found — component is not #[Lazy] or its placeholder markup changed.');
    }

    return $component->call('__lazyLoad', $matches[1]);
}

/**
 * Start every id sequence after the highest id of its table, as on a fresh database. PostgreSQL sequences
 * keep counting across the rolled-back transactions of RefreshDatabase, while SQLite starts again after the
 * highest id. Many tests and the development seeders expect the ids of a fresh database (private key 1, ...).
 * Only sequences that gave a value since their last reset are reset: pg_sequence_last_value() is null after
 * setval(..., false), so a test pays for the tables it used, not for every table.
 */
function restartIdSequences(): void
{
    if (DB::connection()->getDriverName() !== 'pgsql') {
        return;
    }

    DB::unprepared(<<<'SQL'
        DO $$
        DECLARE item record;
        BEGIN
            FOR item IN
                SELECT s.oid::regclass::text AS sequence_name, t.oid::regclass::text AS table_name, a.attname AS column_name
                FROM pg_class s
                JOIN pg_depend d ON d.objid = s.oid AND d.deptype IN ('a', 'i')
                JOIN pg_class t ON t.oid = d.refobjid
                JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = d.refobjsubid
                WHERE s.relkind = 'S' AND CASE WHEN s.relkind = 'S' THEN pg_sequence_last_value(s.oid) END IS NOT NULL
            LOOP
                EXECUTE format('SELECT setval(%L, COALESCE((SELECT max(%I) FROM %s), 0) + 1, false)', item.sequence_name, item.column_name, item.table_name);
            END LOOP;
        END $$;
        SQL);
}

/*
|--------------------------------------------------------------------------
| Test Hooks
|--------------------------------------------------------------------------
|
| Global hooks that run before/after each test. A bare beforeEach() in this file
| only applies to tests in this file, so register them with uses()->in().
|
*/
uses()->beforeEach(function () {
    // Flush the Once memoization cache to ensure tests get fresh data
    Once::flush();

    // Flush the Server identity map cache to ensure tests get fresh data
    Server::flushIdentityMap();

    if (array_intersect([RefreshDatabase::class, LazilyRefreshDatabase::class], class_uses_recursive($this)) !== []) {
        restartIdSequences();
    }

})->in('Feature', 'Unit', 'v4');

uses()->beforeEach(function () {
    // Browser Livewire actions often dispatch events; disable broadcasting for host-side runs.
    config(['broadcasting.default' => 'null']);
})->in('v4/Browser');

function loginAndSkipBoarding(string $email = 'test@example.com', string $password = 'password'): mixed
{
    $page = visit('/login')
        ->fill('email', $email)
        ->fill('password', $password)
        ->click('Login')
        ->wait(1.5);

    // First-login root users land on onboarding; skip when the control exists.
    $page->script(<<<'JS'
        (() => {
            const candidates = Array.from(document.querySelectorAll('button, a, [role="button"]'));
            const skip = candidates.find((el) => (el.textContent || '').trim().toLowerCase() === 'skip setup');
            if (skip) {
                skip.click();
            }
        })()
    JS);
    $page->wait(1.5);

    return $page;
}

/*
|--------------------------------------------------------------------------
| Expectations
|--------------------------------------------------------------------------
|
| When you're writing tests, you often need to check that values meet certain conditions. The
| "expect()" function gives you access to a set of "expectations" methods that you can use
| to assert different things. Of course, you may extend the Expectation API at any time.
|
*/

// expect()->extend('toBeOne', function () {
//     return $this->toBe(1);
// });

/*
|--------------------------------------------------------------------------
| Functions
|--------------------------------------------------------------------------
|
| While Pest is very powerful out-of-the-box, you may have some testing code specific to your
| project that you don't want to repeat in every file. Here you can also expose helpers as
| global functions to help you to reduce the number of lines of code in your test files.
|
*/

// function something()
// {
//     // ..
// }

/**
 * Turns the Nodes instance setting (Settings > Advanced) on or off. Creates the settings row when a test has none.
 */
function setNodesEnabled(bool $enabled): void
{
    $settings = InstanceSettings::query()->find(0) ?? (new InstanceSettings)->forceFill(['id' => 0]);
    $settings->forceFill(['is_nodes_enabled' => $enabled])->save();
    Once::flush();
}

/**
 * The `domains` and `domain_routes` attributes of a cluster workload that serves each host on one container port.
 *
 * @param  list<string>  $hosts
 * @return array{domains: list<string>, domain_routes: list<array{scheme: string, host: string, port: int, path: string, noindex: bool}>}
 */
function nodeDomainAttributes(array $hosts, int $port, string $scheme = 'https'): array
{
    return [
        'domains' => $hosts,
        'domain_routes' => array_map(fn (string $host): array => ['scheme' => $scheme, 'host' => $host, 'port' => $port, 'path' => '', 'noindex' => false], $hosts),
    ];
}

/**
 * The variables that StartSentinel writes to sentinel.env, decoded from its remote script.
 *
 * @return array<string, string>
 */
function sentinelEnvFile(string $script): array
{
    preg_match("#([A-Za-z0-9+/=]+)'\\\\'' \\| base64 -d \\| tee \\S*sentinel\\.env#", $script, $matches);
    expect($matches)->not->toBeEmpty('The script does not write sentinel.env.');

    return collect(explode("\n", trim(base64_decode($matches[1]))))
        ->mapWithKeys(fn (string $line): array => [str($line)->before('=')->toString() => str($line)->after('=')->toString()])
        ->all();
}

/**
 * Fakes all processes and keeps the content and the local mode of every file that
 * Server::uploadProxyFile() copies with scp, keyed by the remote upload path.
 */
function fakeProxyFileUploads(): void
{
    $GLOBALS['proxyFileUploads'] = [];
    $GLOBALS['proxyFileUploadModes'] = [];
    Process::fake(function (PendingProcess $process) {
        if (preg_match("#'(/[^']*coolify-proxy-file-[^']+)'.*'(/tmp/coolify-upload-[0-9a-f]+)'#", (string) $process->command, $matches)) {
            $GLOBALS['proxyFileUploads'][$matches[2]] = file_get_contents($matches[1]);
            $GLOBALS['proxyFileUploadModes'][$matches[2]] = fileperms($matches[1]) & 0777;
        }

        return Process::result();
    });
}

/**
 * The last content written to $file on the server, with Server::uploadProxyFile() or with
 * `echo '<base64>' | base64 -d | tee $file`.
 *
 * @param  array<int, string>  $lines  remote script lines (see Process::assertRan)
 */
function writtenProxyFile(array $lines, string $file): ?string
{
    $content = null;
    foreach ($lines as $line) {
        if (preg_match('#mv -f (/tmp/coolify-upload-[0-9a-f]+) '.preg_quote($file, '#').'$#', $line, $matches)) {
            $content = $GLOBALS['proxyFileUploads'][$matches[1]] ?? null;
        } elseif (str_contains($line, "tee $file") && preg_match("/echo '([A-Za-z0-9+\/=]+)'/", $line, $matches)) {
            $content = base64_decode($matches[1]);
        }
    }

    return $content;
}

/**
 * The mode that Server::uploadProxyFile() set on the upload before it moved the upload to $file.
 *
 * @param  array<int, string>  $lines  remote script lines (see Process::assertRan)
 */
function uploadedProxyFileMode(array $lines, string $file): ?string
{
    $modes = [];
    $mode = null;
    foreach ($lines as $line) {
        if (preg_match('#chmod ([0-7]+) (/tmp/coolify-upload-[0-9a-f]+)$#', $line, $matches)) {
            $modes[$matches[2]] = $matches[1];
        } elseif (preg_match('#mv -f (/tmp/coolify-upload-[0-9a-f]+) '.preg_quote($file, '#').'$#', $line, $matches)) {
            $mode = $modes[$matches[1]] ?? null;
        }
    }

    return $mode;
}

/**
 * Inserts an environment variable next to one with the same key, like older versions could do.
 * The model refuses such a row, so the insert skips it.
 *
 * @param  array<string, mixed>  $attributes
 */
function insertDuplicateEnvironmentVariable(array $attributes): EnvironmentVariable
{
    $id = DB::table('environment_variables')->insertGetId([
        'uuid' => new_public_id(),
        'is_preview' => false,
        'created_at' => now(),
        'updated_at' => now(),
        ...$attributes,
        'value' => encrypt((string) ($attributes['value'] ?? '')),
    ]);

    return EnvironmentVariable::query()->findOrFail($id);
}

function fakeMldsaPrivateKey(): string
{
    $string = fn (string $value): string => pack('N', strlen($value)).$value;
    $key = "openssh-key-v1\0".$string('none').$string('none').$string('').pack('N', 1)
        .$string($string('ssh-mldsa44-ed25519').$string(random_bytes(1344)));

    return "-----BEGIN OPENSSH PRIVATE KEY-----\n".chunk_split(base64_encode($key), 70, "\n")."-----END OPENSSH PRIVATE KEY-----\n";
}
