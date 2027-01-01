<?php

use App\Models\Team;
use GuzzleHttp\Client;
use GuzzleHttp\Promise\Utils;
use Illuminate\Contracts\Encryption\DecryptException;
use Illuminate\Cookie\CookieValuePrefix;
use Illuminate\Encryption\Encrypter;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\MessageBag;
use Illuminate\Support\Str;
use Illuminate\Support\ViewErrorBag;
use Psr\Http\Message\ResponseInterface;
use Symfony\Component\Process\Process;
use Tests\Support\LaravelGoProof;
use Tests\Support\LaravelGoQueue;
use Tests\Support\LaravelGoState;
use Tests\Support\LaravelGoStubs\OutsideWorld;
use Tests\Support\LaravelGoStubs\Rclone;
use Tests\Support\LaravelGoWorker;

/**
 * A PHP server and a Go server of one instance. Each test starts from the same rows.
 */
final class LaravelGoWebLab
{
    public const string HOST = 'coolify.test';

    public const string ORIGIN = 'http://'.self::HOST;

    /** The key of the instance before a rotation of APP_KEY. */
    public const string PREVIOUS_KEY = 'base64:cHJldmlvdXMta2V5LW9mLXRoZS1pbnN0YW5jZS0zMmI=';

    private const string BUILD = '{"resources/css/app.css":{"file":"assets/app-B5n6M7k8.css","src":"resources/css/app.css","isEntry":true},"_vendor-A1b2C3d4.js":{"file":"assets/vendor-A1b2C3d4.js","name":"vendor","css":["assets/vendor-Q9w8E7r6.css"]},"_shared-Z9y8X7w6.js":{"file":"assets/shared-Z9y8X7w6.js","name":"shared","imports":["_vendor-A1b2C3d4.js"]},"resources/js/inertia/app.ts":{"file":"assets/app-H1j2K3l4.js","name":"app","src":"resources/js/inertia/app.ts","isEntry":true,"imports":["_vendor-A1b2C3d4.js","_shared-Z9y8X7w6.js"],"css":["assets/app-P0o9I8u7.css"]}}';

    private static ?self $lab = null;

    /** @var array<string, int> */
    private array $ports = [];

    /** @var list<Process> */
    private array $servers = [];

    /** @var array<string, mixed> */
    public array $ids;

    /** Stubs of all servers and providers. Use LaravelGoWebBrowser::outside(). */
    public readonly OutsideWorld $world;

    /** @var list<string> public IDs of the fixtures */
    public readonly array $known;

    private Redis $redis;

    public static function get(): self
    {
        return self::$lab ??= new self;
    }

    private function __construct()
    {
        $directory = getenv('LARAVEL_GO_WEB_DIR');
        foreach (['public/build', 'views'] as $path) {
            @mkdir("$directory/$path", 0700, true);
        }
        file_put_contents("$directory/public/build/manifest.json", self::BUILD);

        Artisan::call('migrate:fresh', ['--force' => true]);
        $queue = Queue::getFacadeRoot();
        Queue::fake();
        $this->ids = laravelGoWebFixtures();
        Queue::swap($queue);
        $this->known = collect(LaravelGoState::snapshot())->flatMap(fn (array $rows): array => array_filter(array_column($rows, 'uuid')))->values()->all();
        $this->world = OutsideWorld::start();
        // Each reset() empties the storage directory.
        symlink("{$this->world->directory}/storage", "$directory/storage");
        DB::statement('DROP SCHEMA IF EXISTS snapshot CASCADE');
        DB::statement('CREATE SCHEMA snapshot');
        foreach ($this->tables() as $table) {
            DB::statement("CREATE TABLE snapshot.\"$table\" AS TABLE public.\"$table\"");
        }
        $this->redis = new Redis;
        $this->redis->connect('127.0.0.1', (int) getenv('REDIS_PORT'));
        $this->start($directory);
    }

    private function start(string $directory): void
    {
        $db = DB::connection()->getConfig();
        // LARAVEL_GO_WEB_APP_ENV=local compares the features of a development instance, for example the migration of a resource.
        $environment = getenv('LARAVEL_GO_WEB_APP_ENV');
        $common = [
            'APP_ENV' => $environment ?: 'production', 'APP_DEBUG' => 'false', 'APP_NAME' => 'Coolify', 'APP_KEY' => config('app.key'), 'APP_PREVIOUS_KEYS' => ','.self::PREVIOUS_KEY, 'APP_URL' => self::ORIGIN,
            // LARAVEL_GO_WEB_CLOUD=1 compares an instance of Coolify Cloud.
            'SELF_HOSTED' => getenv('LARAVEL_GO_WEB_CLOUD') ? 'false' : 'true', 'COOLIFY_VERSION' => '4.7.13', 'BCRYPT_ROUNDS' => '4', 'PUSHER_APP_KEY' => 'realtime-key', 'PUSHER_HOST' => '', 'PUSHER_PORT' => '',
            'CACHE_PREFIX' => 'pilot_cache_', 'REDIS_PREFIX' => 'pilot_database_', 'HORIZON_PREFIX' => 'pilot_horizon:', 'SESSION_DRIVER' => 'database', 'UI_STACK' => getenv('COOLIFY_GO_ONLY') === 'true' ? 'svelte' : '', 'DATABASE_URL' => false,
            'RESEND_BASE_URL' => 'http://api.resend.com',
            'STRIPE_API_KEY' => 'sk_test', 'STRIPE_PRICE_ID_DYNAMIC_MONTHLY' => 'price_monthly', 'STRIPE_PRICE_ID_DYNAMIC_YEARLY' => 'price_yearly',
        ];
        foreach (['php', 'go'] as $runtime) {
            $socket = stream_socket_server('tcp://127.0.0.1:0');
            $this->ports[$runtime] = (int) Str::afterLast(stream_socket_get_name($socket, false), ':');
            fclose($socket);
        }
        $php = new Process([PHP_BINARY, '-q', '-S', "127.0.0.1:{$this->ports['php']}", '-t', "$directory/public", base_path('tests/Support/LaravelGoWeb/server.php')], base_path(), [
            ...$common, 'LARAVEL_GO_WEB_DIR' => $directory, 'LARAVEL_GO_WEB_WORLD' => $this->world->directory, 'LARAVEL_GO_WEB_WORLD_URL' => $this->world->url, 'VIEW_COMPILED_PATH' => "$directory/views", 'LOG_CHANNEL' => 'single', 'DB_CONNECTION' => 'pgsql', 'DB_DATABASE' => $db['database'],
            'APP_MAINTENANCE_DRIVER' => 'cache', 'APP_MAINTENANCE_STORE' => 'redis', 'CACHE_STORE' => 'redis', 'CACHE_DRIVER' => 'redis', 'QUEUE_CONNECTION' => 'redis', 'BROADCAST_DRIVER' => 'null', 'MAIL_MAILER' => 'array',
            // cURL reads these names, for the clients that do not use the Http facade (the AWS SDK).
            'http_proxy' => $this->world->url, 'no_proxy' => '127.0.0.1,localhost',
        ]);
        // The jobs stay on the queue. Go sends its requests to the stub only when APP_ENV is testing.
        $go = new Process([getenv('LARAVEL_GO_COOLIFY'), 'web'], base_path(), [
            ...$common, ...$this->world->goEnvironment(), ...$environment ? ['APP_ENV' => $environment] : [], 'COOLIFY_QUEUE_URL' => 'redis://127.0.0.1:'.getenv('REDIS_PORT').'/0', 'COOLIFY_GO_WEB_LISTEN' => "127.0.0.1:{$this->ports['go']}", 'COOLIFY_ROOT' => base_path(),
            // COOLIFY_GO_ONLY=true runs the same scenarios as on an installation without PHP.
            'COOLIFY_GO_ONLY' => (string) getenv('COOLIFY_GO_ONLY'), 'COOLIFY_STORAGE' => "$directory/storage", 'COOLIFY_PUBLIC' => "$directory/public",
            'COOLIFY_CACHE_URL' => 'redis://127.0.0.1:'.getenv('REDIS_PORT').'/1',
            'DATABASE_URL' => sprintf('postgres://%s:%s@%s:%s/%s?sslmode=disable', $db['username'], $db['password'], $db['host'], $db['port'], $db['database']),
        ]);
        foreach (['php' => $php, 'go' => $go] as $runtime => $process) {
            $process->setTimeout(null)->start();
            $this->servers[] = $process;
            $deadline = microtime(true) + 20;
            while (! ($connection = @fsockopen('127.0.0.1', $this->ports[$runtime]))) {
                if (! $process->isRunning() || microtime(true) > $deadline) {
                    throw new RuntimeException("The $runtime server did not start: ".$process->getErrorOutput());
                }
                usleep(20_000);
            }
            fclose($connection);
        }
        register_shutdown_function(fn () => [array_map(fn (Process $process) => $process->stop(2), $this->servers), $this->world->stop()]);
    }

    public function errors(): string
    {
        return implode("\n", array_map(fn (Process $process): string => Str::limit($process->getIncrementalErrorOutput(), 3000), $this->servers));
    }

    public function port(string $runtime): int
    {
        return $this->ports[$runtime];
    }

    /** @return list<string> */
    private function tables(): array
    {
        return DB::table('pg_tables')->where('schemaname', 'public')->where('tablename', '!=', 'migrations')->orderBy('tablename')->pluck('tablename')->all();
    }

    /** Puts every row back and clears Redis. TRUNCATE gives empty files, so a query without an ORDER BY reads the rows in the same order in each run. */
    public function reset(): void
    {
        static $tables;
        $tables ??= $this->tables();
        $sql = "SET session_replication_role = replica;\nTRUNCATE ".implode(', ', array_map(fn (string $table): string => "public.\"$table\"", $tables)).";\n";
        foreach ($tables as $table) {
            $sql .= "INSERT INTO public.\"$table\" SELECT * FROM snapshot.\"$table\";\n";
        }
        DB::unprepared("BEGIN;\n$sql SET session_replication_role = DEFAULT;\nCOMMIT;");
        LaravelGoWorker::connect();
        LaravelGoState::resetSequences();
        $this->world->rules([], []);
    }

    /** @return array<string, mixed> the rows of all tables. state() has the random parts of users and sessions. */
    public function rows(): array
    {
        $rows = Arr::except(LaravelGoState::snapshot(), 'sessions');
        $rows['users'] = array_map(fn (array $user): array => Arr::except($user, ['password', 'remember_token', 'two_factor_recovery_codes']), $rows['users']);

        return $rows;
    }

    public function encrypter(): Encrypter
    {
        return new Encrypter(base64_decode(Str::after(config('app.key'), 'base64:')), 'AES-256-CBC');
    }

    /** @return array<string, mixed>|null the raw session as PHP reads it */
    public function rawSession(string $id): ?array
    {
        $payload = DB::table('sessions')->where('id', $id)->value('payload');

        return $payload === null ? null : unserialize($this->encrypter()->decrypt(base64_decode($payload)));
    }

    public function writeSession(string $id, array $data): void
    {
        DB::table('sessions')->where('id', $id)->update(['payload' => base64_encode($this->encrypter()->encrypt(serialize($data)))]);
    }

    /** @return array<string, mixed>|null the session without random and time values */
    public function session(string $id): ?array
    {
        $session = $this->rawSession($id);
        if ($session === null) {
            return null;
        }
        $row = DB::table('sessions')->where('id', $id)->first();
        $team = $session['currentTeam'] ?? null;
        $known = [
            '_token' => fn ($value) => strlen($value),
            'currentTeam' => fn () => $team instanceof Team ? $team->id : $team['id'],
            'errors' => fn (ViewErrorBag $value) => array_map(fn (MessageBag $bag): array => $bag->getMessages(), $value->getBags()),
            'auth' => fn ($value) => abs($value['password_confirmed_at'] - time()) < 60,
            // An OpenID Connect sign-in lasts ten minutes.
            'oidc' => fn (array $value) => array_map(fn (array $flows): array => array_map(fn (array $flow): array => [...$flow, 'expires_at' => abs($flow['expires_at'] - time() - 600) < 60], $flows), $value),
        ];
        foreach ($known as $key => $normalize) {
            if (isset($session[$key])) {
                $session[$key] = $normalize($session[$key]);
            }
        }
        if (isset($session['login']['password_hash'])) {
            $session['login']['password_hash'] = strlen($session['login']['password_hash']);
        }
        $data = Arr::sortRecursive($session);

        return ['user_id' => $row->user_id, 'ip' => $row->ip_address, 'agent' => $row->user_agent, 'fresh' => abs($row->last_activity - time()) < 60, 'data' => $data];
    }

    /** @return array<string, mixed> the rows that requests change, without random and time values */
    public function state(): array
    {
        $users = DB::table('users')->orderBy('id')->get(['id', 'current_team_id', 'password', 'remember_token', 'two_factor_recovery_codes', 'updated_at'])
            ->map(fn (object $user): array => [
                $user->id, $user->current_team_id,
                // A new hash has a random salt.
                DB::table('snapshot.users')->where('id', $user->id)->value('password') === $user->password ? 'old password' : substr((string) $user->password, 0, 7),
                $user->remember_token === null ? null : strlen($user->remember_token),
                $user->two_factor_recovery_codes === null ? null : array_map(
                    fn (string $code): string => str_starts_with($code, 'recovery-') ? $code : preg_replace('/[a-zA-Z0-9]/', 'x', $code),
                    json_decode($this->encrypter()->decrypt($user->two_factor_recovery_codes)),
                ),
                DB::table('snapshot.users')->where('id', $user->id)->value('updated_at') === $user->updated_at,
            ])->all();

        return [
            'users' => $users,
            'sessions' => DB::table('sessions')->orderBy('user_id')->pluck('user_id')->all(),
        ];
    }

    public function redis(): Redis
    {
        $this->redis->select(1);

        return $this->redis;
    }
}

/** One browser. It keeps its cookies when it changes from one runtime to the other. */
final class LaravelGoWebBrowser
{
    /** @var array<string, string> */
    public array $cookies = [];

    /** @var list<array<string, mixed>> */
    public array $log = [];

    /** @var array<string, bool> field => compare the length */
    public array $random = ['password_hash_web' => true];

    /** @var list<array<string, mixed>> */
    private array $transcripts = [];

    /** @var list<array{string, bool}> each request that changes something, and whether it was refused */
    private array $changes = [];

    /** @var list<array{string, bool}> each page, and whether it was refused */
    private array $reads = [];

    /** @var array<string, bool> each reply of outside(), and whether a request of the scenario needed it */
    private array $replies = [];

    /** Whether PHP accepted a request since outside(). */
    private bool $accepted = false;

    /** What the scenario says about its requests, instead of refusals.json. */
    private ?bool $onlyRefusals = null;

    /** Compare the order of the commands of each server only, for a page that reads the servers at the same time. */
    public bool $groupServers = false;

    public function __construct(public readonly LaravelGoWebLab $lab, public string $runtime) {}

    public function on(string $runtime): self
    {
        $this->runtime = $runtime;

        return $this;
    }

    /**
     * Fields with a generated value, in a prop, a row or a job. Their text is replaced everywhere, and only the length is compared.
     */
    public function random(array $fields, bool $sameLength = true): self
    {
        $this->random = array_fill_keys($fields, $sameLength) + $this->random;

        return $this;
    }

    /**
     * Replies of servers and providers for the next requests. OutsideWorld describes the rules.
     *
     * @param  list<array<string, mixed>>  $ssh
     * @param  list<array<string, mixed>>  $http
     */
    public function outside(array $ssh = [], array $http = []): self
    {
        $this->transcripts[] = $this->lab->world->transcript();
        $this->collectUnreached();
        foreach (['ssh' => $ssh, 'http' => $http] as $name => $rules) {
            file_put_contents("{$this->lab->world->directory}/$name-rules.json", json_encode($rules, JSON_THROW_ON_ERROR));
        }
        array_map(unlink(...), [...glob("{$this->lab->world->directory}/*.jsonl"), ...glob("{$this->lab->world->directory}/*-state.json")]);

        return $this;
    }

    /** An intended difference: only Go sends the HTTP requests since outside(). One of them must match the pattern. */
    public function onlyGoAsks(string $pattern): void
    {
        if ($this->runtime === 'go') {
            expect(json_encode($this->lab->world->transcript()['http'], JSON_UNESCAPED_SLASHES))->toMatch($pattern);
            array_map(unlink(...), glob("{$this->lab->world->directory}/*.jsonl"));
        }
    }

    /** @return list<array<string, mixed>> the SSH commands and HTTP requests, in one entry for each outside() */
    public function transcripts(): array
    {
        $transcripts = [...$this->transcripts, $this->lab->world->transcript()];
        foreach ($transcripts as &$transcript) {
            // Go knows the storage directory without the link of PHP.
            array_walk_recursive($transcript, function (mixed &$value): void {
                $value = is_string($value) ? str_replace("{$this->lab->world->directory}/storage", getenv('LARAVEL_GO_WEB_DIR').'/storage', $value) : $value;
            });
            $transcript = Rclone::reveal($transcript);
            // A script of a Git check names its files after a random id. The status of an upgrade has the time.
            array_walk_recursive($transcript['ssh'], function (mixed &$value): void {
                if (is_string($value)) {
                    // An intended difference: Go also accepts the second line that Docker 28 prints for a network that is gone.
                    $value = str_replace('network .* not found|^exit status 1$', 'network .* not found', $value);
                    // The file of an upload, which PHP itself and the server of Go name.
                    $value = preg_replace('#^'.preg_quote(sys_get_temp_dir(), '#').'/(php[A-Za-z0-9]+|upload-\d+)$#', '<upload>', $value);
                    $value = preg_replace_callback('#[A-Za-z0-9+/]{60,}={0,2}#', function (array $match): string {
                        $script = preg_replace(['/(coolify_git_)[a-z0-9-]+/', '/(?<=\|)\d{4}-\d\d-\d\dT[\d:+]+$/'], ['$1<random>', '<time>'], (string) base64_decode($match[0]), count: $found);

                        return $found > 0 ? $script : $match[0];
                    }, $value);
                }
            });
            if ($this->groupServers) {
                usort($transcript['ssh'], fn (array $a, array $b): int => $a['host'] <=> $b['host']);
            }
            foreach ($transcript['http'] as &$request) {
                if (str_contains($request['url'], '//api.stripe.com/')) {
                    $request['headers'] = array_intersect_key($request['headers'], array_flip(['authorization', 'idempotency-key', 'stripe-version']));
                    if (! str_starts_with($request['headers']['idempotency-key'] ?? '', 'coolify-')) {
                        unset($request['headers']['idempotency-key']);
                    }
                    // The SDK does not encode the brackets of a name. A checkout expires some minutes after the request.
                    $request['url'] = str_replace(['%5B', '%5D'], ['[', ']'], $request['url']);
                    $fields = explode('&', str_replace(['%5B', '%5D'], ['[', ']'], preg_replace_callback('/(?<=expires_at=)\d+/', fn (array $time): string => 'in '.round(($time[0] - time()) / 300) * 5 .' minutes', $request['body'])));
                    sort($fields);
                    $request['body'] = implode('&', $fields);
                }
                if (str_starts_with($request['headers']['user-agent'] ?? '', 'aws-sdk-php/')) {
                    // An anonymous request of the AWS SDK.
                    $request['headers'] = ['user-agent' => 'GuzzleHttp/7', ...Arr::except($request['headers'], ['amz-sdk-invocation-id', 'amz-sdk-request', 'user-agent', 'x-amz-user-agent'])];
                }
                if (($request['headers']['content-type'] ?? '') === 'application/x-www-form-urlencoded' && is_string($request['body'] ?? null)) {
                    // The order of the fields of a form has no meaning.
                    $fields = explode('&', $request['body']);
                    sort($fields);
                    $request['body'] = implode('&', $fields);
                }
                if (isset($request['headers']['x-amz-date'])) {
                    $request['headers'] = Arr::except($request['headers'], ['amz-sdk-invocation-id', 'amz-sdk-request', 'authorization', 'user-agent', 'x-amz-date', 'x-amz-user-agent']);
                }
            }
        }

        return $transcripts;
    }

    /** States that PHP refuses every request of the scenario, or that it accepts one. */
    public function onlyRefusals(bool $stated = true): self
    {
        $this->onlyRefusals = $stated;

        return $this;
    }

    /** Fails when the scenario compared less than its name says. */
    public function prove(): void
    {
        $this->collectUnreached();
        $test = str_replace(['__pest_evaluable_', '__→_', '_'], ['', ' > ', ' '], test()->name());
        LaravelGoProof::matchesTheList(trim($test), (string) test()->dataName(), $this->changes ?: $this->reads, array_keys($this->replies, false, true), $this->onlyRefusals);
    }

    /** A refused request does not need the replies. */
    private function collectUnreached(): void
    {
        $this->replies = array_fill_keys($this->lab->world->replies(true), true) + $this->replies;
        if ($this->accepted) {
            $this->replies += array_fill_keys($this->lab->world->replies(false), false);
        }
        $this->accepted = false;
    }

    public function get(string $path, array $headers = []): LaravelGoWebReply
    {
        return $this->send('GET', $path, null, $headers);
    }

    /** An Inertia visit. */
    public function visit(string $path, array $headers = []): LaravelGoWebReply
    {
        return $this->get($path, ['X-Inertia' => 'true', 'X-Requested-With' => 'XMLHttpRequest', 'X-Inertia-Version' => hash_file('xxh128', getenv('LARAVEL_GO_WEB_DIR').'/public/build/manifest.json'), ...$headers]);
    }

    public function post(string $path, array $form = [], array $headers = []): LaravelGoWebReply
    {
        return $this->send('POST', $path, $form, ['X-XSRF-TOKEN' => rawurldecode($this->cookies['XSRF-TOKEN-HTTP'] ?? ''), ...$headers]);
    }

    /** @param array<string, string|null> $headers null leaves out a header */
    public function send(string $method, string $path, ?array $form, array $headers = []): LaravelGoWebReply
    {
        $cookies = implode('; ', array_map(fn (string $name, string $value): string => "$name=$value", array_keys($this->cookies), $this->cookies));
        $options = [
            'http_errors' => false, 'allow_redirects' => false, 'timeout' => 20,
            'headers' => array_filter(['Host' => LaravelGoWebLab::HOST, 'User-Agent' => 'Lab/1.0', 'Accept' => 'text/html', 'Cookie' => $cookies, ...$headers], fn (?string $value): bool => $value !== null && $value !== ''),
        ];
        if ($form !== null) {
            $options[($headers['Content-Type'] ?? '') === 'application/json' ? 'json' : 'form_params'] = $form;
        }
        $response = (new Client)->request($method, 'http://127.0.0.1:'.$this->lab->port($this->runtime).$path, $options);
        $reply = new LaravelGoWebReply($this, $response, ! in_array($method, ['GET', 'HEAD'], true));
        foreach ($reply->setCookies as $name => $cookie) {
            if ($cookie['gone']) {
                unset($this->cookies[$name]);
            } else {
                $this->cookies[$name] = $cookie['value'];
            }
        }
        $change = [strtok("$method $path", '?')." $reply->status", $this->refused($reply, $method, $path)];
        $this->accepted = $this->accepted || ! $change[1];
        in_array($method, ['GET', 'HEAD'], true) ? $this->reads[] = $change : $this->changes[] = $change;

        return $reply;
    }

    private function refused(LaravelGoWebReply $reply, string $method, string $path): bool
    {
        if ($reply->status >= 400) {
            return true;
        }
        // The page of the next step is a refusal, but not of a request that belongs to that step.
        if (preg_match('~/(login|two-factor-challenge|force-password-reset|onboarding)(\?|$)~', (string) $reply->location(), $page) === 1 && ! str_starts_with($path, "/$page[1]")) {
            return true;
        }
        $body = json_decode($reply->body, true);
        if (is_array($body) && ! isset($body['component'])) {
            // A toast is a list or an object, and the first field of both is the type.
            $toasts = array_map(array_first(...), $body['toasts'] ?? []);
            if ($toasts !== []) {
                return array_diff($toasts, ['error']) === [];
            }

            return ($body['success'] ?? true) === false || ! empty($body['error']) || ! empty($body['errors']) || in_array($body['toast']['type'] ?? $body['type'] ?? null, ['error', 'danger'], true);
        }
        // The page of a form shows the errors at once, so they are not in the session after it.
        $flash = $body['flash'] ?? [];
        $toasts = array_column([...$flash['toasts'] ?? [], ...isset($flash['toast']) ? [$flash['toast']] : []], 'type');
        if ($method !== 'GET' && is_array($body) && (! empty($body['props']['errors']) || $toasts !== [] && array_diff($toasts, ['error']) === [])) {
            return true;
        }
        $session = $method === 'GET' || $this->sessionId() === null ? null : $this->lab->rawSession($this->sessionId());
        $new = $session['_flash']['new'] ?? [];

        return in_array('errors', $new, true) || in_array('inertia.flash_data', $new, true) && ($session['inertia']['flash_data']['toast']['type'] ?? null) === 'error';
    }

    /**
     * Sends the same form from several browsers at the same time.
     *
     * @param  list<self>  $browsers
     */
    public static function together(array $browsers, string $path, array $form): void
    {
        $client = new Client;
        $promises = array_map(fn (self $browser) => $client->postAsync('http://127.0.0.1:'.$browser->lab->port($browser->runtime).$path, [
            'http_errors' => false, 'allow_redirects' => false, 'form_params' => $form, 'headers' => [
                'Host' => LaravelGoWebLab::HOST, 'X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP']),
                'Cookie' => implode('; ', array_map(fn (string $name, string $value): string => "$name=$value", array_keys($browser->cookies), $browser->cookies)),
            ],
        ]), $browsers);
        Utils::unwrap($promises);
    }

    /** Runs $change while the project list of this browser waits for the environments table. */
    public function during(Closure $change): void
    {
        $db = DB::connection()->getConfig();
        $lock = new PDO("pgsql:host={$db['host']};port={$db['port']};dbname={$db['database']}", $db['username'], $db['password']);
        $lock->exec('BEGIN; LOCK TABLE environments IN ACCESS EXCLUSIVE MODE');
        $curl = curl_init('http://127.0.0.1:'.$this->lab->port($this->runtime).'/projects?ui=svelte');
        curl_setopt_array($curl, [CURLOPT_RETURNTRANSFER => true, CURLOPT_TIMEOUT => 20, CURLOPT_HTTPHEADER => [
            'Host: '.LaravelGoWebLab::HOST, 'Cookie: coolify_session_http='.$this->cookies['coolify_session_http'],
        ]]);
        $multi = curl_multi_init();
        curl_multi_add_handle($multi, $curl);
        $changed = false;
        do {
            curl_multi_exec($multi, $running);
            curl_multi_select($multi, 0.02);
            if (! $changed && $lock->query("SELECT count(*) FROM pg_locks WHERE relation = 'environments'::regclass AND NOT granted")->fetchColumn() > 0) {
                $change();
                $lock->exec('COMMIT');
                $changed = true;
            }
        } while ($running > 0);
        expect($changed)->toBeTrue()->and(curl_getinfo($curl, CURLINFO_RESPONSE_CODE))->toBe(200);
    }

    /**
     * An intended difference: a page that refuses a user with only a project grant lists the storages, destinations or sources
     * of the team in PHP, and nothing in Go. Every other part of the answers stays in the comparison.
     */
    public function refusedWithoutTeamList(): void
    {
        $refused = array_filter($this->log, fn (array $reply): bool => is_array($reply['body'] ?? null) && ($reply['body']['page'] ?? null)?->component === 'Error' && $reply['status'] === 403);
        expect($refused)->not->toBeEmpty();
        foreach ($refused as $reply) {
            $breadcrumbs = $reply['body']['page']->props->breadcrumbs;
            $this->runtime === 'php' ? $breadcrumbs->switchers = [] : expect($breadcrumbs->switchers)->toBe([]);
        }
    }

    /** Signs the user in, also with the second factor or without a password. It fails when the user is not signed in after it. */
    public function login(string $user = 'owner', array $form = []): LaravelGoWebReply
    {
        [$changes, $reads] = [$this->changes, $this->reads];
        // A user of single sign-on has no password, so the user gets one for this request.
        $noPassword = DB::table('users')->where('email', "$user@coolify.test")->whereNull('password');
        $noPassword = $noPassword->update(['password' => bcrypt(LARAVEL_GO_WEB_PASSWORD)]) === 1;
        $reply = $this->submitLogin($user, $form);
        if ($noPassword) {
            DB::table('users')->where('email', "$user@coolify.test")->update(['password' => null]);
        }
        if (str_contains((string) $reply->location(), 'two-factor-challenge')) {
            $reply = $this->post('/two-factor-challenge?ui=svelte', ['recovery_code' => 'recovery-one-1']);
        }
        $id = DB::table('users')->where('email', "$user@coolify.test")->value('id');
        if ($id === null || DB::table('sessions')->where('id', $this->sessionId())->value('user_id') !== $id) {
            throw new RuntimeException("The login of [$user] did not sign in. Use submitLogin() for a login that is refused.");
        }
        [$this->changes, $this->reads] = [$changes, $reads];

        return $reply;
    }

    /** Sends the login form. A user with a second factor then has the challenge, and is not signed in. */
    public function submitLogin(string $user = 'owner', array $form = []): LaravelGoWebReply
    {
        // The login page itself stays in PHP. Both runs start with its session and token.
        $runtime = $this->runtime;
        $this->on('php')->get('/login?ui=svelte');

        return $this->on($runtime)->post('/login?ui=svelte', ['email' => "$user@coolify.test", 'password' => LARAVEL_GO_WEB_PASSWORD, ...$form]);
    }

    /** The plain value of an encrypted cookie. */
    public function cookie(string $name): ?string
    {
        if (! isset($this->cookies[$name])) {
            return null;
        }
        try {
            $value = $this->lab->encrypter()->decrypt(rawurldecode($this->cookies[$name]), false);
        } catch (DecryptException) {
            return null;
        }

        return CookieValuePrefix::validate($name, $value, [$this->lab->encrypter()->getKey()]);
    }

    public function setCookie(string $name, string $value): void
    {
        $this->cookies[$name] = rawurlencode($this->lab->encrypter()->encrypt(CookieValuePrefix::create($name, $this->lab->encrypter()->getKey()).$value, false));
    }

    public function sessionId(): ?string
    {
        return $this->cookie('coolify_session_http');
    }

    /** @return array<string, mixed>|null */
    public function session(): ?array
    {
        return $this->sessionId() === null ? null : $this->lab->session($this->sessionId());
    }

    /** The other runtime. */
    public function switched(): self
    {
        return $this->on($this->runtime === 'php' ? 'go' : 'php');
    }

    public function forgetSession(): void
    {
        unset($this->cookies['coolify_session_http']);
    }
}

/** One response in a form that is equal for both runtimes. */
final class LaravelGoWebReply
{
    public readonly int $status;

    public readonly string $body;

    /** @var array<string, array{value: string, gone: bool, attributes: string}> */
    public array $setCookies = [];

    /** @param bool $form tells that the request was not a GET request */
    public function __construct(LaravelGoWebBrowser $browser, private readonly ResponseInterface $response, private readonly bool $form = true)
    {
        $this->status = $response->getStatusCode();
        // A login changes the user, so the version of the avatar is the time of the login.
        $this->body = preg_replace_callback('/(?<=\?v=)\d+/', fn (array $match): string => abs(time() - (int) $match[0]) < 600 ? 'now' : $match[0], (string) $response->getBody());
        foreach ($response->getHeader('Set-Cookie') as $line) {
            [$pair, $attributes] = explode(';', $line, 2) + [1 => ''];
            // PHP counts Max-Age from its own clock, so it can miss some seconds.
            $attributes = preg_replace_callback('/max-age=(\d+)/i', fn (array $match): string => 'max-age='.round((int) $match[1], (int) $match[1] > 1000 ? -2 : -1), $attributes);
            [$name, $value] = explode('=', $pair, 2);
            $age = (int) (preg_match('/max-age=(-?\d+)/i', $attributes, $match) ? $match[1] : -1);
            $this->setCookies[$name] = ['value' => $value, 'gone' => $age === 0, 'attributes' => $this->sorted(preg_replace('/expires=[^;]*;?/i', '', strtolower($attributes)), ';')];
        }
        $browser->log[] = $this->facts();
    }

    private function sorted(string $list, string $separator): string
    {
        return collect(explode($separator, $list))->map(fn (string $part): string => trim($part))->filter()->sort()->implode($separator.' ');
    }

    public function header(string $name): ?string
    {
        return $this->response->hasHeader($name) ? $this->response->getHeaderLine($name) : null;
    }

    public function location(): ?string
    {
        return $this->header('Location');
    }

    /** The Inertia page object of a JSON or HTML response. Objects stay objects, so {} and [] differ. */
    public function page(): ?object
    {
        if ($this->header('X-Inertia')) {
            return json_decode($this->body);
        }

        return preg_match('~<script data-page="app" type="application/json">(.*?)</script>~s', $this->body, $match) ? json_decode($match[1]) : null;
    }

    /** @return array<string, mixed> */
    public function facts(): array
    {
        $headers = [];
        foreach (['Location', 'Content-Type', 'Cache-Control', 'Vary', 'X-Inertia', 'X-Inertia-Location', 'X-Inertia-Version', 'X-Inertia-Redirect', 'X-RateLimit-Limit', 'X-RateLimit-Remaining', 'X-Retry-After', 'X-Coolify-Runtime'] as $name) {
            $headers[$name] = $this->header($name);
        }
        if (isset($headers['Cache-Control'])) {
            $headers['Cache-Control'] = $this->sorted($headers['Cache-Control'], ',');
        }
        $headers['Retry-After'] = $this->header('Retry-After') === null ? null : (int) $this->header('Retry-After') >= 50;
        $body = null;
        if ($page = $this->page()) {
            if (is_array($page->props->teams ?? null) && isset($page->props->teams[0]->current)) {
                // The query has no order, so the database can return the teams of the user in any order.
                usort($page->props->teams, fn (object $a, object $b): int => $a->id <=> $b->id);
            }
            if ($this->form && isset($page->props->nav)) {
                // An intended difference: after a form, only Go keeps the entry of the page active in the menu.
                $page->props->nav = withoutActiveEntries($page->props->nav);
            }
            if (getenv('COOLIFY_GO_ONLY') === 'true') {
                // Without PHP there is no classic interface, and the pages do not mention it.
                unset($page->props->uiAlphaBadge);
                // The error page of PHP shows the answer of the provider, which can hold a secret. The page of Go does not.
                if (str_starts_with($page->props->message ?? '', 'HTTP request returned status code')) {
                    $page->props->message = 'Server Error';
                }
            }
            $body = ['page' => $page];
            if (! $this->header('X-Inertia')) {
                // The document around the page. Whitespace has no meaning there, and the token is random.
                $html = preg_replace(['~<script data-page="app".*?</script>~s', '~(csrf-token" content=")[^"]{40}~', '~\s+~'], ['', '$1', ' '], $this->body);
                $body['html'] = str_replace('> <', '><', $html);
            }
        } elseif (str_contains((string) $headers['Content-Type'], 'json')) {
            $body = json_decode($this->body);
        }
        $body = withoutGoPages($body);

        return ['status' => $this->status, 'headers' => array_filter($headers, fn (mixed $value): bool => $value !== null), 'body' => $body,
            'cookies' => Arr::sortRecursive(array_map(fn (array $cookie): array => Arr::except($cookie, 'value'), $this->setCookies))];
    }
}

/** The menu without its active entries. */
function withoutActiveEntries(mixed $value): mixed
{
    if (is_object($value)) {
        unset($value->active, $value->activeSubmenu);
        foreach (get_object_vars($value) as $key => $item) {
            $value->{$key} = withoutActiveEntries($item);
        }
    }

    return is_array($value) ? array_map(withoutActiveEntries(...), $value) : $value;
}

/** Removes what only Go shows: the entries of Settings > Workers in the sidebar and in the search, and its path. */
function withoutGoPages(mixed $value): mixed
{
    if (is_string($value)) {
        return preg_replace('~,"(?:\\\\)?/settings(?:\\\\)?/workers"|"(?:\\\\)?/settings(?:\\\\)?/workers",?~', '', $value);
    }
    if (is_object($value)) {
        foreach (get_object_vars($value) as $key => $item) {
            $value->{$key} = withoutGoPages($item);
        }
    }
    if (! is_array($value)) {
        return $value;
    }
    $kept = array_filter($value, fn (mixed $item): bool => ! (is_object($item) && is_string($link = $item->href ?? $item->link ?? null) && str_ends_with($link, '/settings/workers')));

    return array_map(withoutGoPages(...), count($kept) === count($value) ? $value : array_values($kept));
}

/**
 * Replies of outside() for a list of cases, where each case needs only some of them.
 *
 * @param  list<array<string, mixed>>  $replies
 * @return list<array<string, mixed>>
 */
function optionalReplies(array $replies): array
{
    return array_map(fn (array $reply): array => [...$reply, 'optional' => true], $replies);
}

/** Replaces generated and current values, so that both runs are equal. The same generated ID must still be at the same places. */
function comparableWebRun(array $run, LaravelGoWebBrowser $browser): array
{
    $generated = [];
    $collect = function (mixed $value) use (&$collect, &$generated, $browser): void {
        foreach ((array) $value as $key => $item) {
            if (isset($browser->random[$key])) {
                $texts = is_array($item) ? $item : [$item];
                array_walk_recursive($texts, function (mixed $text) use (&$generated, $key, $browser): void {
                    if (is_string($text) && strlen($text) > 5) {
                        $name = "<random $key".($browser->random[$key] ? ' '.strlen($text) : '').'>';
                        // A text inside JSON has escaped slashes.
                        $generated[$text] = $generated[str_replace('/', '\\/', $text)] = $name;
                    }
                });
            } elseif (is_array($item) || is_object($item)) {
                $collect($item);
            }
        }
    };
    $collect($run);
    preg_match_all('/\.coolify-write-test-[a-z0-9]{12}/', (string) json_encode($run, JSON_PARTIAL_OUTPUT_ON_ERROR), $files);
    $generated += array_fill_keys($files[0], '.coolify-write-test-<random>');
    // The signature of a presigned URL covers the time.
    preg_match_all('/(?<=X-Amz-Signature=)[0-9a-f]{64}/', (string) json_encode($run, JSON_PARTIAL_OUTPUT_ON_ERROR), $signatures);
    $generated += array_fill_keys($signatures[0], '<signature>');
    // The token of a download, which an error page has in its URL.
    preg_match_all('~(?<=/files/download/)[A-Za-z0-9]{64}~', (string) json_encode($run, JSON_PARTIAL_OUTPUT_ON_ERROR | JSON_UNESCAPED_SLASHES), $tokens);
    $generated += array_fill_keys($tokens[0], '<random token>');
    // Temporary files of the proxy pages: the copy of acme.json, its backups, and the kept Compose files.
    preg_match_all('/coolify-acme-[A-Za-z0-9]{6,}|(?<=acme\.json\.coolify-|\.restore-)[0-9a-f]{16}|(?<=\.backup-)[0-9a-f]{8}(?=\.tmp)|\d{4}-\d\d-\d\d_\d\d-\d\d-\d\d|\d{8}T\d{6}Z?/', (string) json_encode($run, JSON_PARTIAL_OUTPUT_ON_ERROR), $files);
    $generated += array_fill_keys($files[0], '<random or time>');
    // Only Go checks that acme.json did not change after it was read.
    array_walk_recursive($run, function (mixed &$value): void {
        $value = is_string($value) ? preg_replace('~if \[ "\$\(sha256sum.*? exit 1; fi; ~', '', $value) ?? $value : $value;
    });
    $text = (string) json_encode($run, JSON_PARTIAL_OUTPUT_ON_ERROR);
    // A generated time of day can be the time of a row of the same second.
    $times = preg_grep('/^\d\d:\d\d:\d\d$/', array_map(strval(...), array_keys($generated)));
    foreach ($times as $time) {
        $generated += array_fill_keys([gmdate('Y-m-d')."T$time", gmdate('Y-m-d')." $time"], '<real now>');
    }
    preg_match_all('/\b\d seconds? ago\b/', $text, $ages);
    $generated += array_fill_keys($ages[0], '<seconds> ago');
    preg_match_all('/\b(?:Retry|[Tt]ry again) in \d+ seconds?\b/', $text, $waits);
    $generated += array_fill_keys($waits[0], 'Try again in <n> seconds');
    // A limit of 120 seconds, some seconds after it started. Another limit is still a difference.
    preg_match_all('/\bwait 1(?:1\d|20) seconds\b/', $text, $waits);
    $generated += array_fill_keys($waits[0], 'wait <almost 120> seconds');

    return LaravelGoState::normalize($run, $browser->lab->known, $generated);
}

/**
 * An intended difference: Go writes an audit event for a wrong two-factor code. LaravelGoAccessTest checks it.
 *
 * @param  array<string, array<mixed>>  $tables
 * @return array<string, array<mixed>>
 */
function withoutWrongCodes(array $tables): array
{
    $events = array_filter($tables['audit_events'] ?? [], fn (array $row): bool => $row['event'] !== 'auth.user.two_factor_failed');
    if (count($events) < count($tables['audit_events'] ?? [])) {
        $ids = range(1, max(1, count($events)));
        $tables['audit_events'] = $events === [] ? [] : array_combine($ids, array_map(fn (array $row, int $id): array => ['id' => $id] + $row, $events, $ids));
    }

    return $tables;
}

/**
 * Runs a scenario in PHP and in Go from the same rows and compares every response, the session, the rows of all tables, the
 * audit events, the queued jobs, the SSH commands and the HTTP requests. The scenario returns what the test wants to assert by
 * itself.
 */
function inBothRuntimes(Closure $scenario): mixed
{
    $lab = LaravelGoWebLab::get();
    $seen = $results = [];
    $started = microtime(true);
    foreach (['php', 'go'] as $runtime) {
        $lab->reset();
        $before = $lab->rows();
        $browser = new LaravelGoWebBrowser($lab, $runtime);
        $results[$runtime] = $scenario($browser, $lab);
        // The class of a job selects its queue, which differs on Coolify Cloud.
        config(['constants.coolify.self_hosted' => ! getenv('LARAVEL_GO_WEB_CLOUD')]);
        LaravelGoQueue::settle();
        $seen[$runtime] = comparableWebRun([
            'log' => $browser->log, 'session' => $browser->session(), 'state' => $lab->state(), 'rows' => LaravelGoState::diff($before, withoutWrongCodes($lab->rows())),
            'jobs' => LaravelGoQueue::jobs(), 'outside' => $browser->transcripts(),
        ], $browser);
        if ($runtime === 'php') {
            $browser->prove();
        }
    }
    $seen['go'] = LaravelGoState::alignTimes($seen['php'], $seen['go'], (int) ceil(microtime(true) - $started));
    try {
        foreach ($seen['php']['log'] as $i => $reply) {
            expect($seen['go']['log'][$i] ?? null)->toEqual($reply, "Response $i");
        }
        expect(count($seen['go']['log']))->toBe(count($seen['php']['log']));
        foreach (['session', 'state', 'rows', 'jobs', 'outside'] as $part) {
            expect($seen['go'][$part])->toEqual($seen['php'][$part], $part);
        }
        // With COOLIFY_GO_ONLY, Go logs each request or job that needs PHP.
        expect($lab->errors())->not->toContain('no php:');
    } catch (Throwable $e) {
        fwrite(STDERR, $lab->errors());
        if ($directory = getenv('LARAVEL_GO_WEB_DUMP')) {
            // Both runs in full, because the message shortens nested values.
            file_put_contents($directory.'/'.hrtime(true).'.json', json_encode(['test' => test()->name(), ...$seen], JSON_PRETTY_PRINT | JSON_PARTIAL_OUTPUT_ON_ERROR));
        }
        throw $e;
    }

    return $results['go'];
}
