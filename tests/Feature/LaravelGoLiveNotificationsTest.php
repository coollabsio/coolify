<?php

use App\Queue\GoHandoff;
use Illuminate\Cache\RateLimiter;
use Illuminate\Contracts\Broadcasting\ShouldBroadcast;
use Illuminate\Notifications\Notification;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Broadcast;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\RateLimiter as RateLimiterFacade;
use Illuminate\Support\Facades\Redis;
use Illuminate\Support\Once;
use Symfony\Component\Finder\Finder;
use Symfony\Component\Process\Process;
use Tests\Support\LaravelGoDatabases;
use Tests\Support\LaravelGoQueue;
use Tests\Support\LaravelGoState;
use Tests\Support\LaravelGoStubs\OutsideWorld;
use Tests\Support\LaravelGoWorker;

/*
 * Sends every notification with Laravel and with the Go worker, through every channel, to the same stub server. Both
 * must send the same requests and leave the same rows. tests/Support/LaravelGoNotifications/cases.php has the cases.
 */

const NOTIFICATION_CASES = __DIR__.'/../Support/LaravelGoNotifications/cases.php';

/**
 * The notifications and the broadcast events.
 *
 * @return list<string>
 */
function classesOfGoMessages(): array
{
    $classes = [];
    foreach (['Notifications', 'Events'] as $namespace) {
        foreach (Finder::create()->files()->name('*.php')->in(app_path($namespace)) as $file) {
            $class = new ReflectionClass("App\\$namespace\\".strtr(substr($file->getRelativePathname(), 0, -4), '/', '\\'));
            if (! $class->isAbstract() && ($class->isSubclassOf(Notification::class) && $class->hasMethod('via') || $class->implementsInterface(ShouldBroadcast::class))) {
                $classes[] = $class->getName();
            }
        }
    }
    sort($classes);

    return $classes;
}

dataset('notifications', function () {
    $selected = array_filter(explode(',', (string) getenv('LARAVEL_GO_CASES')));
    foreach (['classes', 'delivery', 'events'] as $group) {
        foreach ((require NOTIFICATION_CASES)[$group] ?? [] as $class => $cases) {
            foreach (array_keys($cases) as $case) {
                if ($selected === [] || collect($selected)->contains(fn (string $part): bool => str_contains("$class: $case", $part))) {
                    yield "$class: $case" => [$group, $class, $case];
                }
            }
        }
    }
});

it('has a case for every notification and broadcast event', function () {
    ['classes' => $notifications, 'events' => $events, 'php' => $php] = require NOTIFICATION_CASES;
    $ported = [...array_map(fn (string $class): string => "App\\Notifications\\$class", array_keys($notifications)), ...array_map(fn (string $class): string => "App\\Events\\$class", array_keys($events))];

    expect(collect([...$ported, ...array_keys($php)])->sort()->values()->all())->toBe(classesOfGoMessages())
        ->and(array_diff($ported, GoHandoff::ALLOWED))->toBe([]);
})->skip(! getenv('LARAVEL_GO_WORKER'), 'Run scripts/test-laravel-go-live-jobs.');

it('sends the notification from Go as PHP does', function (string $group, string $class, string $name) {
    $this->travelTo('2026-03-04 05:06:07');
    LaravelGoWorker::connect();
    $file = require NOTIFICATION_CASES;
    $case = $file[$group][$class][$name] + ['args' => [], 'before' => null, 'http' => [], 'env' => [], 'cache' => [], 'smtp' => null, 'check' => null, 'sent' => true, 'notifiable' => ['model' => 'Team', 'id' => 30]];

    static $seeded = null;
    if ($seeded === null) {
        $seeded = LaravelGoDatabases::clone(LaravelGoDatabases::template());
        LaravelGoDatabases::use($seeded);
        $this->travelTo('2026-03-01 00:00:00', $file['seed']);
        $this->travelTo('2026-03-04 05:06:07');
    }
    $world = OutsideWorld::start(http: [...$case['http'], ['match' => 'POST ', 'body' => ['id' => 'one']]]);
    $world->usePhp();
    $smtp = null;
    if ($case['smtp'] !== null) {
        $smtp = new Process([PHP_BINARY, __DIR__.'/../Support/LaravelGoStubs/smtp-server.php', "$world->directory/smtp-port", "$world->directory/smtp.jsonl", $case['smtp']], timeout: null);
        $smtp->start();
        for ($i = 0; $i < 250 && ! is_file("$world->directory/smtp-port"); $i++) {
            usleep(20_000);
        }
        $smtpPort = (int) file_get_contents("$world->directory/smtp-port");
    }
    putenv('RESEND_BASE_URL=http://api.resend.com');
    config(['broadcasting.default' => 'reverb', 'broadcasting.connections.reverb.options.host' => 'reverb.test']);
    Broadcast::purge('reverb');
    $databases = [];
    $this->beforeApplicationDestroyed(function () use (&$databases, $world, $smtp) {
        $smtp?->stop(1);
        $world->stop();
        putenv('RESEND_BASE_URL');
        DB::purge('pgsql');
        array_map(LaravelGoDatabases::drop(...), $databases);
    });

    $results = $logs = [];
    foreach (['php', 'go'] as $runtime) {
        $databases[] = $database = LaravelGoDatabases::clone($seeded);
        LaravelGoDatabases::use($database);
        LaravelGoWorker::connect();
        Once::flush();
        // It keeps the cache store of its first use.
        app()->forgetInstance(RateLimiter::class);
        RateLimiterFacade::clearResolvedInstances();
        $world->reset();
        if ($case['before']) {
            $case['before']($smtpPort ?? 0);
        }
        LaravelGoQueue::clear();
        $before = LaravelGoState::snapshot();

        $job = $group === 'events' ? ['class' => "App\\Events\\$class", 'args' => $case['args']]
            : ['class' => "App\\Notifications\\$class", 'args' => ['notifiable' => $case['notifiable']] + $case['args']];
        $env = $runtime === 'php' ? [] : $case['env'] + $world->goEnvironment() + [
            'RESEND_BASE_URL' => 'http://api.resend.com',
            'PUSHER_BACKEND_HOST' => 'reverb.test',
            'COOLIFY_GO_JOBS' => 'Events,Notifications,SendMessageToDiscordJob,SendMessageToGotifyJob,SendMessageToNtfyJob,SendMessageToPushoverJob,SendMessageToSlackJob,SendMessageToTelegramJob,SendWebhookJob',
        ];
        LaravelGoWorker::push($job, $env);
        if ($runtime === 'php') {
            Artisan::call('queue:work', ['--stop-when-empty' => true, '--queue' => 'high,default,low', '--tries' => 1, '--sleep' => 0, '--timeout' => 0]);
            $delays = array_map(fn (float $due): int => (int) $due - now()->getTimestamp(), array_values(Redis::connection()->zrange('queues:high:delayed', 0, -1, true)));
        } else {
            $logs = LaravelGoWorker::drain($env);
            preg_match_all('/runs again in (\d+) seconds/', $logs, $matches);
            $delays = array_values(array_filter(array_map(intval(...), $matches[1])));
            expect(array_column(LaravelGoQueue::jobs(), 'class'))->toBe([], "Go left jobs to PHP:\n$logs");
        }
        sort($delays);

        $requests = array_map(checkedReverbRequest(...), $world->transcript()['http']);
        usort($requests, fn (array $a, array $b): int => json_encode($a) <=> json_encode($b));
        $results[$runtime] = LaravelGoState::normalize([
            'requests' => $requests,
            'emails' => is_file("$world->directory/smtp.jsonl") ? array_map(fn (string $line): array => json_decode($line, true), file("$world->directory/smtp.jsonl")) : [],
            'retries' => $delays,
            'failed' => DB::table('failed_jobs')->count(),
            'rows' => array_diff_key(LaravelGoState::diff($before, LaravelGoState::snapshot()), ['failed_jobs' => true]),
            'cache' => array_combine($case['cache'], array_map(fn (string $key): array => [Cache::get($key), (int) ceil(Redis::connection('cache')->ttl(config('cache.prefix').$key) / 30)], $case['cache'])),
        ]);
    }

    expect([...$results['php']['requests'], ...$results['php']['emails']] !== [])->toBe($case['sent'], 'PHP must send something, so that the case compares something.')
        ->and($results['go'])->toEqual($results['php'], "The log of the Go worker:\n$logs");
    if ($case['check']) {
        $case['check']($results['php']);
    }
})->with('notifications')->skip(! getenv('LARAVEL_GO_WORKER'), 'Run scripts/test-laravel-go-live-jobs.');

/**
 * Check the time and the signature of a request to Reverb, and remove them, because the time is the real one.
 *
 * @param  array<string, mixed>  $request
 * @return array<string, mixed>
 */
function checkedReverbRequest(array $request): array
{
    if (parse_url($request['url'], PHP_URL_HOST) !== 'reverb.test') {
        return $request;
    }
    parse_str((string) parse_url($request['url'], PHP_URL_QUERY), $query);
    $signature = Arr::pull($query, 'auth_signature');
    ksort($query);
    $path = parse_url($request['url'], PHP_URL_PATH);
    expect($signature)->toBe(hash_hmac('sha256', "POST\n$path\n".urldecode(http_build_query($query)), config('broadcasting.connections.reverb.secret')))
        ->and(abs(time() - (int) Arr::pull($query, 'auth_timestamp')))->toBeLessThan(60);
    unset($request['headers']['x-pusher-library']);
    $data = json_decode($request['body']['data'], true);
    if (isset($data['payload'])) {
        // Each encryption is different, so compare the serialized text.
        $data['payload'] = decrypt($data['payload'], false);
        $request['body']['data'] = $data;
        unset($request['headers']['content-length'], $query['body_md5']);
    }

    return ['url' => strtok($request['url'], '?'), 'query' => $query] + $request;
}
