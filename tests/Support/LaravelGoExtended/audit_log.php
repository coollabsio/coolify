<?php

use App\Models\PersonalAccessToken;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\File;
use Illuminate\Support\Facades\Log;
use PHPUnit\Framework\Assert;

// PHP and Go write the optional audit file for refused requests: the same line and the same files after the rotation.
return static function (object $f, Closure $get): void {
    $root = sys_get_temp_dir().'/laravel-go-audit-'.bin2hex(random_bytes(6));
    $php = "$root/php";
    $go = "$root/go/storage/logs";
    foreach ([$php, $go] as $folder) {
        File::makeDirectory($folder, recursive: true);
        foreach (['2020-01-01', '2020-01-02', '2020-01-03'] as $day) {
            File::put("$folder/audit-$day.log", $day);
        }
        File::put("$folder/laravel-2020-01-01.log", 'other');
    }
    foreach (['release.json', 'database'] as $name) {
        symlink(base_path($name), "$root/go/$name");
    }
    $channel = config('logging.channels.audit');
    config(['logging.channels.audit.path' => "$php/audit.log", 'logging.channels.audit.days' => 2]);
    Log::forgetChannel('audit');
    // PHP logs the same refusal one time in a window. Forget the refusals of the other case files.
    Cache::flush();
    $env = [
        'COOLIFY_ROOT' => "$root/go",
        'COOLIFY_API_EFFECTS' => 'true',
        'COOLIFY_CACHE_URL' => getenv('LARAVEL_GO_CACHE_URL'),
        'REDIS_PREFIX' => 'laravel_go_audit_',
        'CACHE_PREFIX' => 'cache_',
        'LOG_AUDIT_DAYS' => '2',
    ];
    $lines = static function (string $folder): array {
        $files = File::glob("$folder/audit-*.log");
        Assert::assertCount(2, $files, 'Different number of files after the rotation');

        // The time and the order of the keys differ. The length of the line proves that it is escaped alike.
        return array_map(static function (string $line): array {
            Assert::assertMatchesRegularExpression('/^\[\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\] /', $line);
            $context = json_decode(preg_replace('/\n(?=.)/', '\\n', trim(substr($line, strpos($line, '{')))), true, flags: JSON_THROW_ON_ERROR);
            ksort($context);

            return [strlen($line), substr($line, 22, strpos($line, '{') - 22), $context];
        }, preg_split('/(?<= \n)(?=\[)/', File::get(end($files))));
    };
    try {
        PersonalAccessToken::query()->where('name', 'deploy')->where('team_id', (string) $f->team->id)->sole()
            ->update(['name' => "CI/é <b> & x\ny\\n password=hunter2hunter2 https://user:pass@example.test/a me@example.test"]);
        $get('/api/v1/projects', 401, 'anonymous', $env);
        $get('/api/v1/projects/missing', 403, 'deploy', $env);
        $get('/api/v1/teams', 403, 'project', $env);
        $expected = $lines($php);
        Assert::assertCount(3, $expected);
        foreach ($lines($go) as $index => $line) {
            Assert::assertSame($expected[$index][1], $line[1], "Different start of line $index");
            Assert::assertSame($expected[$index][2], $line[2], "Different context in line $index: ".json_encode([$expected[$index][2], $line[2]]));
            Assert::assertSame($expected[$index][0], $line[0], "Different length of line $index");
        }
        Assert::assertCount(count($expected), $lines($go));
        Assert::assertFileExists("$go/laravel-2020-01-01.log");

        // A higher level keeps the warnings out of the file.
        $before = File::get(last(File::glob("$go/audit-*.log")));
        $get('/api/v1/servers', 403, 'project', ['LOG_AUDIT_LEVEL' => 'error', ...$env]);
        Assert::assertSame($before, File::get(last(File::glob("$go/audit-*.log"))));
    } finally {
        // The later case files must not write to the deleted directory, which would create it again.
        config(['logging.channels.audit' => $channel]);
        Log::forgetChannel('audit');
        File::delete(["$root/go/release.json", "$root/go/database"]);
        File::deleteDirectory($root);
    }
};
