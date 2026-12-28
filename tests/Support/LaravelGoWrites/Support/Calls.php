<?php

namespace Tests\Support\LaravelGoWrites\Support;

use App\Actions\Search\BuildSearchIndex;
use App\Models\Server;
use Carbon\CarbonImmutable;
use Closure;
use Illuminate\Http\Request;
use Illuminate\Http\UploadedFile;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Once;
use Illuminate\Support\Str;
use Symfony\Component\HttpFoundation\StreamedResponse;
use Symfony\Component\Process\Process;
use Tests\Support\LaravelGoDatabases;
use Tests\Support\LaravelGoProof;
use Tests\Support\LaravelGoQueue;
use Tests\Support\LaravelGoState;
use Tests\Support\LaravelGoStubs\OutsideWorld;
use Tests\Support\LaravelGoStubs\Rclone;
use Tests\TestCase;

/**
 * The $call of a case file. The PHP run records what each request does, and the Go run compares itself with it.
 */
final class Calls
{
    private const HEADERS = ['content-type', 'cache-control', 'location', 'allow', 'retry-after', 'x-ratelimit-limit'];

    /** @var list<string> */
    public array $failures = [];

    /** @var list<array{label: string, result: mixed}> */
    private array $recorded = [];

    private int $step = 0;

    private bool $go = false;

    /** PHP does not have the routes of the case, so each call only gives its expected status. */
    private bool $alone = false;

    private ?string $label = null;

    private ?object $fixtures = null;

    /** @var array<string, bool> field => compare the length */
    private array $random = [];

    /** @var list<string> */
    private array $watched = [];

    /** @var list<string> */
    private array $warnings = [];

    /** @var list<string> */
    private array $intended = [];

    /** @var array<string, string>|null */
    private ?array $files = null;

    /** @var array<string, bool> each reply of outside(), and whether a call of the area reached it */
    private array $replies = [];

    private readonly string $guard;

    /**
     * Compare the JSON text of an MCP tool as JSON, because objects of a Go API route have another key order.
     */
    public bool $openToolText = false;

    /**
     * @param  list<string>  $known  public IDs of the fixtures
     */
    public function __construct(private readonly TestCase $test, private readonly OutsideWorld $world, private readonly array $known)
    {
        $this->guard = config('auth.defaults.guard');
    }

    public function start(bool $go, object $fixtures, bool $alone = false): void
    {
        [$this->go, $this->fixtures, $this->step, $this->random, $this->watched, $this->warnings] = [$go, $fixtures, 0, [], [], []];
        [$this->files, $this->replies, $this->alone, $this->intended] = [null, [], $alone, []];
        $this->world->rules([], []);
    }

    public function finish(): void
    {
        if (! $this->go) {
            LaravelGoProof::everyReplyWasUsed(array_keys($this->replies, false, true));
        }
        if ($this->go && ! $this->alone && $this->step !== count($this->recorded)) {
            $this->failures[] = 'PHP made '.count($this->recorded)." calls, Go made $this->step";
        }
    }

    /**
     * Send one request, and compare its response, rows, audit events, queued jobs, cleared caches, SSH and HTTP calls.
     *
     * @param  array<array-key, mixed>|string|null  $body  JSON fields, or the raw body
     * @param  array<string, string>  $headers
     * @return mixed the decoded response, for example to read the uuid of a new record
     */
    public function __invoke(string $method, string $path, array|string|null $body = null, int $status = 200, string $role = 'root', array $headers = []): mixed
    {
        $label = '#'.($this->step + 1)." $role $method ".($this->label ?? $path);
        $this->test->travelTo(CarbonImmutable::parse('2026-02-03 04:05:06.7', 'UTC')->addMinutes($this->step));
        $headers += ['Accept' => 'application/json', 'Content-Type' => 'application/json', 'User-Agent' => 'CoolifyParity/1'];
        if (! array_key_exists($role, $this->fixtures->tokens)) {
            throw new \InvalidArgumentException("Unknown role [$role].");
        }
        if ($this->fixtures->tokens[$role] !== null) {
            $headers['Authorization'] = 'Bearer '.$this->fixtures->tokens[$role];
        }
        $body = is_array($body) ? json_encode($body, JSON_THROW_ON_ERROR) : $body;
        $tool = McpReplay::request($method, $path, $body);
        if ($tool !== null) {
            [$method, $path, $body, $this->openToolText] = ['POST', '/mcp', $tool, true];
            $headers = ['Accept' => 'application/json, text/event-stream', 'Content-Type' => 'application/json'] + $headers;
        }

        $caches = [...array_map(BuildSearchIndex::cacheKey(...), [0, $this->fixtures->team->id, $this->fixtures->other->team->id]), ...$this->watched];
        foreach ($caches as $key) {
            Cache::put($key, 'stale', 3600);
        }
        LaravelGoQueue::clear();
        LaravelGoState::resetSequences();
        $this->world->reset();
        foreach (array_keys($this->files ?? []) as $age => $file) {
            Storage::disk('local')->put($file, $this->files[$file]);
            touch(dirname(Storage::disk('local')->path($file)), time() - 60 * ($age + 1));
        }
        $before = LaravelGoState::snapshot();
        $this->resetRequest();
        $response = $this->go ? $this->sendToGo($method, $path, $body, $headers) : $this->sendToPhp($method, $path, $body, $headers);
        $this->resetRequest();
        LaravelGoQueue::settle();
        $this->replies = array_fill_keys($this->world->replies(true), true) + $this->replies + array_fill_keys($this->world->replies(false), false);

        $result = $this->comparable([
            'status' => $response['status'],
            'headers' => $response['headers'],
            'body' => $response['body'],
            'rows' => LaravelGoState::diff($before, LaravelGoState::snapshot()),
            'jobs' => LaravelGoQueue::jobs(),
            'cleared caches' => array_values(array_filter($caches, fn (string $key): bool => ! Cache::has($key))),
            ...($this->files === null ? [] : ['files' => [...Storage::disk('local')->allFiles('upload'), ...Storage::disk('local')->allFiles('chunks')]]),
            ...$this->transcript(),
        ]);
        if ($tool !== null) {
            $this->openToolText = false;
            $payload = McpReplay::payload($response['raw']);
            $this->compare($label, $result, $result['status']); // The access and the fields of a tool can differ from its route.

            return $payload;
        }
        $this->compare($label, $result, $status);

        return json_decode($response['raw'], true);
    }

    /**
     * The path uuid wins in Go, but PHP reads $request->uuid, which prefers the body and the query. So PHP gets the uuid of
     * the path in the same field, and Go must give the same result with $uuid there. The field is in the body, or in the
     * query when $body is null.
     *
     * @param  array<string, mixed>|null  $body
     */
    public function withOtherUuid(string $method, string $path, mixed $uuid, ?array $body = [], int $status = 200, string $role = 'root'): mixed
    {
        $own = app('router')->getRoutes()->match(Request::create($path, $method))->parameter('uuid');
        $sent = $this->go ? $uuid : $own;
        if ($body === null) {
            $this->label = $path;
            $path .= (str_contains($path, '?') ? '&' : '?').http_build_query(['uuid' => $sent]);
        } else {
            $body = ['uuid' => $sent] + $body;
        }

        try {
            return $this($method, $path, $body, $status, $role);
        } finally {
            $this->label = null;
        }
    }

    /**
     * Answers for SSH commands and HTTP requests of the next calls. OutsideWorld describes the rules.
     *
     * @param  list<array<string, mixed>>  $ssh
     * @param  list<array<string, mixed>>  $http
     */
    public function outside(array $ssh = [], array $http = []): void
    {
        $this->world->rules($ssh, $http);
    }

    /**
     * Fields with a generated value. Their text is replaced everywhere in the result of a call, and only the length is
     * compared. Use $sameLength false for generated names.
     */
    public function random(array $fields, bool $sameLength = true): void
    {
        $this->random = array_fill_keys($fields, $sameLength) + $this->random;
    }

    /**
     * More cache keys that PHP forgets. The search caches are always checked.
     */
    public function watchCache(string ...$keys): void
    {
        array_push($this->watched, ...$keys);
    }

    /**
     * Files on the local disk before each of the next calls, the newest folder first. The files in "upload" and "chunks"
     * after the call are compared. Null ends this.
     *
     * @param  array<string, string>|null  $files
     */
    public function files(?array $files): void
    {
        config(['filesystems.disks.local.root' => $this->world->directory.'/storage/app']);
        Storage::forgetDisk('local');
        $this->files = $files;
    }

    /**
     * Texts of warnings that Go logs in the next calls, where PHP also continues after a failure. Any other log fails.
     */
    public function mayLog(string ...$texts): void
    {
        $this->warnings = $texts;
    }

    /**
     * Intended differences: the next call may differ in these parts of its result, for example "rows.audit_events", and must
     * differ in each of them.
     */
    public function differs(string ...$parts): void
    {
        $this->intended = $parts;
    }

    /**
     * A request to S3 has headers of the AWS SDK and a signature with the time of the clock.
     *
     * @return array{ssh: list<array<string, mixed>>, http: list<array<string, mixed>>}
     */
    private function transcript(): array
    {
        $transcript = $this->world->transcript();
        foreach ($transcript['http'] as &$request) {
            if (isset($request['headers']['x-amz-date'])) {
                $request['headers'] = array_diff_key($request['headers'], array_flip(['amz-sdk-invocation-id', 'amz-sdk-request', 'authorization', 'user-agent', 'x-amz-date', 'x-amz-user-agent']));
            }
        }

        return Rclone::reveal($transcript);
    }

    /**
     * @param  array<string, string>  $headers
     * @return array{status: int, headers: array<string, string|null>, body: mixed, raw: string}
     */
    private function sendToPhp(string $method, string $path, ?string $body, array $headers): array
    {
        $server = [];
        foreach ($headers as $name => $value) {
            $name = strtoupper(strtr($name, '-', '_'));
            $server[$name === 'CONTENT_TYPE' ? $name : "HTTP_$name"] = $value;
        }
        [$fields, $uploads] = str_starts_with($server['CONTENT_TYPE'] ?? '', 'multipart/form-data') ? self::form($body ?? '', $server['CONTENT_TYPE']) : [[], []];
        $response = $this->test->call($method, $path, $fields, files: $uploads, server: $server, content: $body ?? '');

        $content = $response->baseResponse instanceof StreamedResponse ? $response->streamedContent() : (string) $response->getContent();

        return $this->response($response->getStatusCode(), fn (string $name): ?string => $response->headers->get($name), $content);
    }

    /**
     * The fields and files of a multipart body, which PHP parses only for a real request.
     *
     * @return array{array<string, string>, array<string, UploadedFile>}
     */
    private static function form(string $body, string $type): array
    {
        [$fields, $uploads] = [[], []];
        foreach (array_slice(explode('--'.Str::after($type, 'boundary='), $body), 1, -1) as $part) {
            [$head, $content] = explode("\r\n\r\n", substr($part, 2, -2), 2);
            preg_match('/ name="([^"]*)"(?:; filename="([^"]*)")?/', $head, $match);
            if (! isset($match[2])) {
                $fields[$match[1]] = $content;

                continue;
            }
            $file = tempnam(sys_get_temp_dir(), 'upload');
            file_put_contents($file, $content);
            $uploads[$match[1]] = new UploadedFile($file, $match[2], test: true);
        }

        return [$fields, $uploads];
    }

    /**
     * @param  array<string, string>  $headers
     * @return array{status: int, headers: array<string, string|null>, body: mixed, raw: string}
     */
    private function sendToGo(string $method, string $path, ?string $body, array $headers): array
    {
        $env = ['APP_ENV' => (string) config('app.env')] + $this->world->goEnvironment() + [
            'APP_KEY' => config('app.key'),
            'DATABASE_URL' => LaravelGoDatabases::url(config('database.connections.pgsql.database')),
            'COOLIFY_ROOT' => base_path(),
            'COOLIFY_VERSION' => config('constants.coolify.version'),
            'COOLIFY_CLOUD' => isCloud() ? 'true' : 'false',
            'COOLIFY_EXTENDED_API' => 'true',
            'COOLIFY_API_EFFECTS' => 'true',
            'COOLIFY_API_WRITES' => 'true',
            'COOLIFY_GO_WEBHOOKS' => 'true',
            'COOLIFY_PROJECT_WRITES' => 'true',
            'COOLIFY_GO_MCP' => 'true',
            'STRIPE_API_KEY' => (string) config('subscription.stripe_api_key'),
            'STRIPE_WEBHOOK_SECRET' => (string) config('subscription.stripe_webhook_secret'),
            'REDIS_PREFIX' => config('database.redis.options.prefix'),
            'CACHE_PREFIX' => config('cache.prefix'),
            'HORIZON_PREFIX' => config('horizon.prefix'),
            'API_RATE_LIMIT' => (string) config('api.rate_limit'),
            'API_FAILED_REQUEST_RATE_LIMIT' => (string) config('api.failed_request_rate_limit'),
        ];
        // Symfony's process, because TestCase refuses unfaked SSH commands of Laravel's process.
        $process = new Process([getenv('LARAVEL_GO_COOLIFY'), 'api', '--request'], base_path(), $env, json_encode([
            'method' => $method, 'path' => $path, 'headers' => $headers, ...(mb_check_encoding($body ?? '', 'UTF-8') ? ['raw' => $body ?? ''] : ['bytes' => base64_encode($body)]), 'now' => now()->toRfc3339String(true),
        ], JSON_THROW_ON_ERROR), 60);
        $process->run();
        $log = implode("\n", array_filter(explode("\n", trim($process->getErrorOutput())), fn (string $line): bool => $line !== '' && ! Str::contains($line, $this->warnings)));
        if ($log !== '') {
            $this->failures[] = "$method $path: the log of Go: ".Str::limit($log, 2000);
        }
        if (! $process->isSuccessful()) {
            throw new StopCase;
        }
        $response = json_decode($process->getOutput(), true, flags: JSON_THROW_ON_ERROR);
        $received = array_change_key_case($response['headers']);

        return $this->response($response['status'], fn (string $name): ?string => $received[$name] ?? null, $response['body']);
    }

    /**
     * @return array{status: int, headers: array<string, string|null>, body: mixed, raw: string}
     */
    private function response(int $status, Closure $header, string $raw): array
    {
        $headers = [];
        foreach (self::HEADERS as $name) {
            $headers[$name] = $header($name);
        }
        // Objects stay objects, so that {} and [] differ.
        $body = $raw !== '' && str_starts_with($headers['content-type'] ?? '', 'application/json') ? json_decode($raw, flags: JSON_THROW_ON_ERROR) : $raw;
        if ($this->openToolText && isset($body->result->content[0]->text)) {
            $body->result->content[0]->text = json_decode($body->result->content[0]->text) ?? $body->result->content[0]->text;
        }

        return compact('status', 'headers', 'body', 'raw');
    }

    /**
     * Sanctum and Eloquent keep state between the requests of one process.
     */
    private function resetRequest(): void
    {
        request()->headers->remove('Authorization');
        app('auth')->shouldUse($this->guard);
        app('auth')->forgetGuards();
        app()->forgetScopedInstances();
        Once::flush();
        Server::flushIdentityMap();
    }

    private function comparable(array $result): mixed
    {
        $generated = [];
        $collect = function (mixed $value) use (&$collect, &$generated): void {
            foreach ((array) $value as $key => $item) {
                if (isset($this->random[$key])) {
                    // A changed column has [old, new], and an encrypted one has ['encrypted' => value].
                    $texts = is_array($item) ? $item : [$item];
                    array_walk_recursive($texts, function (mixed $text) use (&$generated, $key): void {
                        if (is_string($text) && strlen($text) > 5) {
                            // encrypt() serializes the value of an environment variable.
                            $text = preg_replace('/^s:\d+:"(.*)";$/s', '$1', $text);
                            $generated[$text === '' ? '<empty>' : $text] = "<random $key".($this->random[$key] ? ' '.strlen($text) : '').'>';
                        }
                    });
                } elseif (is_array($item) || is_object($item)) {
                    $collect($item);
                }
            }
        };
        $collect($result);

        // S3Storage::testConnection() writes a file with a random name.
        preg_match_all('/\.coolify-write-test-[a-z0-9]{12}/', (string) json_encode($result, JSON_PARTIAL_OUTPUT_ON_ERROR), $files);
        $generated += array_fill_keys($files[0], '.coolify-write-test-<random>');

        return LaravelGoState::normalize($result, $this->known, $generated);
    }

    private function compare(string $label, mixed $result, int $expected): void
    {
        $step = $this->step++;
        [$intended, $this->intended] = [array_fill_keys($this->intended, false), []];
        $label = LaravelGoState::normalize($label, $this->known);
        if (! $this->go || $this->alone) {
            $this->recorded[] = compact('label', 'result');
            if ($result['status'] !== $expected) {
                $this->failures[] = "$label: ".($this->go ? 'Go' : 'PHP')." replied {$result['status']}, the case expects $expected. ".json_encode($result['body']);
                throw new StopCase;
            }

            return;
        }
        $php = $this->recorded[$step] ?? null;
        if ($php === null || $php['label'] !== $label) {
            $this->failures[] = "$label: the case made another call in PHP";
            throw new StopCase;
        }
        Mcp::withoutGoTools($result['body']);
        foreach (self::differences($php['result'], $result, '') as $difference) {
            // PHP copies config_key to the clone of a database, also when it is null.
            if (preg_match('~/databases/.+/clone$~', $label) && str_ends_with($difference, '.config_key is missing in Go')) {
                continue;
            }
            $part = Arr::first(array_keys($intended), fn (string $part): bool => preg_match('~^'.preg_quote($part).'[. ]~', $difference) === 1);
            if ($part !== null) {
                $intended[$part] = true;

                continue;
            }
            $this->failures[] = "$label: $difference";
        }
        foreach (array_keys($intended, false, true) as $part) {
            $this->failures[] = "$label: $part does not differ, but the case says that it does";
        }
        // The later calls would only repeat this failure.
        if ($php['result']['status'] !== $result['status']) {
            throw new StopCase;
        }
    }

    /**
     * Names each field that differs. The values can be secrets, so they are shown only with LARAVEL_GO_SHOW=1.
     *
     * @return iterable<string>
     */
    private static function differences(mixed $php, mixed $go, string $path): iterable
    {
        if (get_debug_type($php) !== get_debug_type($go) || ! is_array($php) && ! is_object($php)) {
            if ($php !== $go) {
                $detail = getenv('LARAVEL_GO_SHOW') ? 'PHP '.json_encode($php).', Go '.json_encode($go) : 'PHP '.get_debug_type($php).', Go '.get_debug_type($go);
                yield ltrim($path, '.')." differs ($detail)";
            }

            return;
        }
        [$php, $go] = [(array) $php, (array) $go];
        foreach ($php + $go as $key => $value) {
            if (! array_key_exists($key, $go)) {
                yield ltrim("$path.$key", '.').' is missing in Go'.(getenv('LARAVEL_GO_SHOW') ? ': '.json_encode($value) : '');
            } elseif (! array_key_exists($key, $php)) {
                yield ltrim("$path.$key", '.').' is only in Go'.(getenv('LARAVEL_GO_SHOW') ? ': '.json_encode($value) : '');
            } else {
                yield from self::differences($php[$key], $go[$key], "$path.$key");
            }
        }
    }
}
