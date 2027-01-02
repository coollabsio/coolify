<?php

use Illuminate\Contracts\Console\Kernel;
use Illuminate\Process\Factory;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\File;
use Illuminate\Support\Facades\Redis;
use Illuminate\Support\Facades\Storage;
use Symfony\Component\Console\Input\StringInput;
use Symfony\Component\Console\Output\BufferedOutput;
use Symfony\Component\Process\Process;
use Tests\Support\LaravelGoDatabases;
use Tests\Support\LaravelGoProof;
use Tests\Support\LaravelGoQueue;
use Tests\Support\LaravelGoState;
use Tests\Support\LaravelGoStubs\OutsideWorld;
use Tests\Support\LaravelGoWorker;

/*
 * Runs each case of tests/Support/LaravelGoCommands in two copies of one seeded database: with artisan, and with the Go
 * program. Both must leave the same exit code, rows, queued jobs, SSH commands, HTTP requests, cache keys, and files.
 *
 * A case has the command line, and optionally: "php" (the command line of PHP when it is another one), "input" (the answers
 * to the questions, or one list for each runtime), "exit", "env" (both runtimes), "config" (what PHP made of the
 * environment, or a closure), "before", "after", "ssh", "http", "curl" (the public IPv4 and IPv6 address), "output" (false when the texts differ),
 * "unordered" (SSH commands run at the same time), "different" (a closure that removes a stated difference), "idle", "runtimes" (only Go, for a
 * command that fails in PHP), and "check".
 */

dataset('commands', function () {
    $selected = array_filter(explode(',', (string) getenv('LARAVEL_GO_CASES')));
    foreach (glob(dirname(__DIR__).'/Support/LaravelGoCommands/*.php') as $file) {
        $area = basename($file, '.php');
        if ($selected === [] || in_array($area, $selected, true)) {
            foreach (array_keys((require $file)['cases']) as $case) {
                yield "$area: $case" => [$file, $case];
            }
        }
    }
});

it('runs the command in Go with the same results as in PHP', function (string $file, string $name) {
    $this->travelTo('2026-03-04 05:06:07');
    LaravelGoWorker::connect();
    ['seed' => $seed, 'cases' => $cases] = require $file;
    $case = $cases[$name] + ['php' => null, 'input' => '', 'exit' => 0, 'env' => [], 'config' => [], 'before' => null, 'after' => null, 'ssh' => [], 'http' => [], 'curl' => ['', ''], 'output' => true, 'different' => null, 'idle' => false, 'unordered' => false, 'runtimes' => ['php', 'go'], 'check' => null];
    $world = OutsideWorld::start(ssh: $case['ssh'], http: $case['http']);
    $world->usePhp();
    file_put_contents("$world->directory/curl", "#!/bin/sh\ncase \"\$*\" in *-4s*) echo '{$case['curl'][0]}';; *) echo '{$case['curl'][1]}';; esac\n");
    chmod("$world->directory/curl", 0700);
    // A seed or a command must find only the files of this test.
    foreach (['backups', 'images'] as $disk) {
        config(["filesystems.disks.$disk.root" => storage_path("app/$disk")]);
        Storage::forgetDisk($disk);
    }
    expect(storage_path())->toStartWith($world->directory);
    $seeded = LaravelGoDatabases::seeded($file, function () use ($seed) {
        $this->travelTo('2026-03-01 00:00:00', $seed);
        $this->travelTo('2026-03-04 05:06:07');
    });
    $databases = [];
    $this->beforeApplicationDestroyed(function () use (&$databases, $world, $case) {
        $world->stop();
        array_map(fn (string $name) => setCommandEnvironment($name, null), array_keys($case['env']));
        DB::purge('pgsql');
        array_map(LaravelGoDatabases::drop(...), $databases);
    });

    $results = [];
    $log = '';
    foreach ($case['runtimes'] as $runtime) {
        $databases[] = $database = LaravelGoDatabases::clone($seeded);
        LaravelGoDatabases::use($database);
        LaravelGoWorker::connect();
        $world->reset();
        if ($case['before']) {
            $case['before']("$world->directory/storage");
        }
        LaravelGoQueue::clear();
        $before = LaravelGoState::snapshot();
        $input = is_array($case['input']) ? $case['input'][$runtime] : $case['input'];
        if ($runtime === 'php') {
            array_map(setCommandEnvironment(...), array_keys($case['env']), $case['env']);
            is_array($case['config']) ? config($case['config']) : $case['config']();
            [$exit, $output] = artisanCommand($case['php'] ?? $case['command'], $input);
        } else {
            [$exit, $output, $log] = coolifyCommand($case['command'], $input, $case['env'] + $world->goEnvironment());
        }
        if ($case['after']) {
            $case['after']();
        }
        LaravelGoQueue::settle();
        $result = [
            'exit' => $exit,
            'output' => $case['output'] ? commandLines($output, $world->directory) : [],
            'rows' => LaravelGoState::diff($before, LaravelGoState::snapshot()),
            'queued' => LaravelGoQueue::jobs(),
            'outside' => transcript($world, $case['unordered']),
            'cache' => cachedValues(),
            'files' => storedFiles("$world->directory/storage"),
        ];
        if ($dump = getenv('LARAVEL_GO_DUMP')) {
            file_put_contents("$dump/".preg_replace('/\W+/', '-', $name).".$runtime.txt", "$output\n--- log\n$log\n--- state\n".json_encode($result, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_PARTIAL_OUTPUT_ON_ERROR));
        }
        if ($runtime === 'php') {
            $unused = $world->replies(false);
            LaravelGoProof::somethingHappened(Arr::only($result, ['rows', 'queued', 'outside']), ! $case['idle'], 'The command');
        }
        $results[$runtime] = LaravelGoState::normalize($case['different'] ? $case['different']($result, $runtime) : $result);
    }

    if ($case['runtimes'] === ['go']) {
        expect($results['go']['exit'])->toBe($case['exit'], "The log of Go:\n$log");
        $case['check']($results['go']);

        return;
    }
    expect($results['php']['exit'])->toBe($case['exit'], 'The exit code of PHP is not the one that the case expects.')
        ->and($results['go'])->toEqual($results['php'], "The log of Go:\n$log")
        ->and($unused)->toBe([]);
    if ($case['check']) {
        $case['check']($results['php']);
    }
})->with('commands')->skip(! getenv('LARAVEL_GO_COOLIFY'), 'Run scripts/test-laravel-go-commands.');

it('generates the service templates in Go like in PHP', function () {
    $root = sys_get_temp_dir().'/coolify-templates-'.bin2hex(random_bytes(4));
    $this->beforeApplicationDestroyed(function () use ($root) {
        app()->setBasePath(dirname(__DIR__, 2));
        File::deleteDirectory($root);
    });
    File::copyDirectory(base_path('templates/compose'), "$root/templates/compose");
    File::copy(base_path('release.json'), "$root/release.json");
    $date = ['GIT_AUTHOR_DATE' => '2026-03-04T05:06:07+02:00', 'GIT_COMMITTER_DATE' => '2026-03-04T05:06:07+02:00'];
    foreach ([['init', '-q'], ['add', '.'], ['-c', 'user.name=Test', '-c', 'user.email=test@example.com', '-c', 'commit.gpgsign=false', 'commit', '-qm', 'Templates']] as $arguments) {
        (new Process(['git', ...$arguments], $root, $date))->mustRun();
    }
    // Not in a commit, with a gap in the tags, without a slogan, and with every flag.
    file_put_contents("$root/templates/compose/new-tool_x.yml", "# tags: a,, B\n# amd_only: true\n# arm_only: yes\n# outdated: 1\n# env_file: new.env\nservices:\n  a:\n    image: 'a/b:1'\n    environment:\n      - SERVICE_URL_A=ü\n");
    file_put_contents("$root/templates/compose/new.env", "A=\$SERVICE_URL_A\n");

    $results = [];
    foreach (['php', 'go'] as $runtime) {
        if ($runtime === 'php') {
            app()->setBasePath($root);
            Illuminate\Support\Facades\Process::swap(new Factory);
            expect(Artisan::call('generate:services'))->toBe(0);
        } else {
            (new Process([getenv('LARAVEL_GO_COOLIFY'), 'generate:services'], null, ['COOLIFY_ROOT' => $root]))->setTimeout(120)->mustRun();
        }
        foreach (['service-templates-latest.json', 'service-templates.json'] as $file) {
            $results[$runtime][$file] = file_get_contents("$root/templates/$file");
            unlink("$root/templates/$file");
        }
    }

    expect(count(json_decode($results['php']['service-templates.json'], true)))->toBeGreaterThan(300)
        ->and($results['go'] === $results['php'])->toBeTrue();
})->skip(! getenv('LARAVEL_GO_COOLIFY'), 'Run scripts/test-laravel-go-commands.');

function setCommandEnvironment(string $name, ?string $value): void
{
    if ($value === null) {
        putenv($name);
        unset($_ENV[$name], $_SERVER[$name]);

        return;
    }
    putenv("$name=$value");
    $_ENV[$name] = $_SERVER[$name] = $value;
}

/**
 * @return array{int, string}
 */
function artisanCommand(string $line, string $answers): array
{
    // The caches of the framework belong to this checkout. Only the cache of the application is compared.
    Artisan::command('optimize', fn () => 0);
    Artisan::command('optimize:clear', fn () => Cache::flush());
    $input = new StringInput($line);
    $stream = fopen('php://memory', 'r+');
    fwrite($stream, $answers);
    rewind($stream);
    $input->setStream($stream);
    $output = new BufferedOutput;
    ob_start();
    try {
        $exit = app(Kernel::class)->handle($input, $output);
    } finally {
        $echoed = ob_get_clean();
    }

    return [$exit, $echoed.$output->fetch()];
}

/**
 * @param  array<string, string>  $env
 * @return array{int, string, string}
 */
function coolifyCommand(string $line, string $answers, array $env): array
{
    $process = Process::fromShellCommandline('exec '.escapeshellarg(getenv('LARAVEL_GO_COOLIFY')).' '.$line, base_path(), $env + [
        'APP_KEY' => config('app.key'),
        'COOLIFY_TEST_NOW' => now()->toRfc3339String(true),
        'DB_DATABASE' => config('database.connections.pgsql.database'),
        'DATABASE_URL' => LaravelGoDatabases::url(config('database.connections.pgsql.database')),
        'COOLIFY_ROOT' => base_path(),
        'COOLIFY_VERSION' => config('constants.coolify.version'),
    ], $answers, 120);
    $process->run();

    return [$process->getExitCode(), $process->getOutput(), $process->getErrorOutput()];
}

/**
 * The texts without colors, boxes, questions, and empty lines.
 *
 * @return list<string>
 */
function commandLines(string $output, string $directory): array
{
    $output = str_replace($directory, '<directory>', preg_replace('/\e\[[0-9;?]*[A-Za-z]/', '', $output));
    $lines = array_map(fn (string $line): string => preg_replace('/^[\s│┌└┐┘─>❯]+|[\s│┌└┐┘─]+$/u', '', $line), explode("\n", $output));

    return array_values(array_filter($lines, fn (string $line): bool => $line !== '' && ! str_ends_with($line, ':') && ! str_ends_with($line, ']') && ! preg_match('/\d+\/\d+ \[/', $line)));
}

/**
 * The name of a known hosts file has a hash of its content, which has the random ID of a server.
 *
 * @return array{ssh: list<array<string, mixed>>, http: list<array<string, mixed>>}
 */
function transcript(OutsideWorld $world, bool $unordered): array
{
    $calls = json_decode(preg_replace('/(known_hosts_[a-z0-9]{24}_)[0-9a-f]{16}/', '$1<hash>', json_encode($world->transcript(), JSON_THROW_ON_ERROR)), true);
    if ($unordered) {
        usort($calls['ssh'], fn (array $a, array $b): int => json_encode($a) <=> json_encode($b));
    }

    return $calls;
}

/**
 * @return array<string, mixed>
 */
function cachedValues(): array
{
    $prefix = config('database.redis.options.prefix').config('cache.prefix');
    $values = [];
    foreach (Redis::connection('cache')->keys(config('cache.prefix').'*') as $key) {
        $values[substr($key, strlen($prefix))] = Cache::get(substr($key, strlen($prefix)));
    }
    ksort($values);

    return $values;
}

/**
 * @return array<string, array{string, int, string}> the mode, the owner, and the content of each file
 */
function storedFiles(string $directory): array
{
    $files = [];
    foreach (new RecursiveIteratorIterator(new RecursiveDirectoryIterator($directory, FilesystemIterator::SKIP_DOTS), RecursiveIteratorIterator::SELF_FIRST) as $file) {
        $path = substr((string) $file, strlen($directory) + 1);
        if (! str_starts_with($path, 'app/ssh/known_hosts/') && ! str_starts_with($path, 'framework')) {
            $content = $file->isFile() ? file_get_contents((string) $file) : '';
            $files[$path] = [decoct($file->getPerms() & 0777), $file->getOwner(), str_ends_with($path, '.gz') ? gzdecode($content) : $content];
        }
    }
    ksort($files);

    return $files;
}
