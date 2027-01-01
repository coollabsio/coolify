<?php

namespace Tests\Support\LaravelGoAccess;

use Closure;
use GuzzleHttp\Client;
use GuzzleHttp\Cookie\CookieJar;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Redis;
use Psr\Http\Message\ResponseInterface;
use RuntimeException;
use Symfony\Component\Process\Process;
use Tests\Support\LaravelGoDatabases;
use Tests\Support\LaravelGoStubs\OutsideWorld;
use Tests\Support\LaravelGoWorker;

/**
 * The API and the web server of Go on one seeded database, as on an installation without PHP. reset() brings the rows back.
 */
final class Instance
{
    public readonly OutsideWorld $world;

    /** @var array<string, CookieJar> */
    private array $sessions = [];

    /** @var array<string, string> */
    private array $origins = [];

    /** @var list<Process> */
    private array $servers = [];

    private string $directory;

    private static ?self $last = null;

    /** @param Closure(): mixed $seed @param array<string, string> $settings environment variables of both servers */
    public function __construct(Closure $seed, public mixed $fixtures = null, private array $settings = [])
    {
        // Each test has one instance, and PostgreSQL has a limited number of connections.
        self::$last?->stop();
        $database = LaravelGoDatabases::clone(LaravelGoDatabases::template());
        LaravelGoDatabases::use($database);
        LaravelGoWorker::connect();
        $this->world = OutsideWorld::start();
        $this->fixtures = $seed();
        $this->directory = sys_get_temp_dir().'/coolify-access-'.bin2hex(random_bytes(6));
        mkdir("$this->directory/public/build", 0700, true);
        file_put_contents("$this->directory/public/build/manifest.json", '{"resources/css/app.css":{"file":"assets/app.css"},"resources/js/inertia/app.ts":{"file":"assets/app.js"}}'.str_repeat(' ', 240));
        self::$last = $this;
        $this->start($database);
        register_shutdown_function($this->stop(...));
    }

    /** Signs the users in with their password, and keeps the rows for reset(). @param array<string, string> $emails */
    public function ready(array $emails): void
    {
        $this->sessions['guest'] = new CookieJar;
        $this->web(null, 'GET', '/login');
        foreach ($emails as $name => $email) {
            $this->sessions[$name] = new CookieJar;
            $this->web($name, 'GET', '/login');
            $reply = $this->web($name, 'POST', '/login', ['email' => $email, 'password' => 'password']);
            if ($reply->getStatusCode() !== 302 || str_contains($reply->getHeaderLine('Location'), 'login')) {
                throw new RuntimeException("$name cannot sign in: ".$reply->getStatusCode().' '.$reply->getHeaderLine('Location').$this->errors());
            }
        }
        DB::statement('CREATE SCHEMA snapshot');
        foreach ($this->tables() as $table) {
            DB::statement("CREATE TABLE snapshot.\"$table\" AS TABLE public.\"$table\"");
        }
        // Each changed row leaves the name of its table, but not the traces that a request leaves by itself.
        DB::unprepared('CREATE TABLE snapshot.changes (name text); CREATE FUNCTION snapshot.note() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO snapshot.changes VALUES (TG_OP || \' \' || TG_TABLE_NAME); RETURN NULL; END $$;');
        foreach (array_diff($this->tables(), ['sessions']) as $table) {
            DB::statement("CREATE TRIGGER note AFTER INSERT OR DELETE ON public.\"$table\" FOR EACH ROW EXECUTE FUNCTION snapshot.note()");
            $table === 'personal_access_tokens' || DB::statement("CREATE TRIGGER note_update AFTER UPDATE ON public.\"$table\" FOR EACH ROW WHEN (OLD::text IS DISTINCT FROM NEW::text) EXECUTE FUNCTION snapshot.note()");
        }
    }

    /** The next rows of all tables get ids from this number. */
    public static function countFrom(int $id): void
    {
        foreach (DB::select("SELECT sequencename FROM pg_sequences WHERE schemaname = 'public'") as $sequence) {
            DB::statement("SELECT setval('public.\"$sequence->sequencename\"', $id)");
        }
    }

    /**
     * What the requests since the last reset() did: changed rows, jobs, SSH commands and HTTP calls.
     *
     * @return list<string>
     */
    public function effects(): array
    {
        $calls = $this->world->transcript();

        return [
            ...DB::table('snapshot.changes')->distinct()->orderBy('name')->pluck('name')->all(),
            ...array_map(fn (string $payload): string => 'job '.json_decode($payload, true)['class'], $this->jobs()),
            ...array_map(fn (array $call): string => 'ssh', $calls['ssh']),
            ...array_map(fn (array $call): string => 'http', $calls['http']),
        ];
    }

    /**
     * The texts of what the requests since the last reset() wrote or sent.
     *
     * @return array<string, string>
     */
    public function written(): array
    {
        $written = ['jobs' => json_encode($this->jobs()), 'calls' => json_encode($this->world->transcript())];
        foreach (DB::table('snapshot.changes')->distinct()->pluck('name') as $change) {
            [, $table] = explode(' ', $change);
            foreach (DB::select("(SELECT t::text AS row FROM public.\"$table\" t EXCEPT SELECT t::text FROM snapshot.\"$table\" t) UNION ALL (SELECT 'was: ' || t::text FROM snapshot.\"$table\" t EXCEPT SELECT 'was: ' || t::text FROM public.\"$table\" t)") as $row) {
                $written[$table] = ($written[$table] ?? '')."\n$row->row";
            }
        }

        return $written;
    }

    public function reset(): void
    {
        $sql = 'TRUNCATE snapshot.changes, '.implode(', ', array_map(fn (string $table): string => "public.\"$table\"", $this->tables())).";\n";
        foreach ($this->tables() as $table) {
            $sql .= "INSERT INTO public.\"$table\" SELECT * FROM snapshot.\"$table\";\n";
        }
        DB::unprepared("BEGIN; SET session_replication_role = replica;\n$sql SET session_replication_role = DEFAULT; COMMIT;");
        LaravelGoWorker::connect();
        foreach (Redis::connection()->command('rawCommand', ['KEYS', 'queues:{go-queues:*']) as $key) {
            Redis::connection()->command('rawCommand', ['DEL', $key]);
        }
        $this->world->rules([], []);
    }

    /** Without PHP, all jobs go to the worker of Go. @return list<string> */
    private function jobs(): array
    {
        return array_values(Redis::connection()->command('rawCommand', ['HVALS', 'queues:{go-queues:pilot_database_inbox}:payloads']) ?: []);
    }

    /** @param array<string, mixed>|null $body */
    public function api(?string $token, string $method, string $path, ?array $body = null, array $headers = []): ResponseInterface
    {
        return (new Client)->request($method, $this->origins['api'].$path, [
            'http_errors' => false, 'allow_redirects' => false, 'timeout' => 60,
            'headers' => $headers + ['Accept' => 'application/json'] + ($token === null ? [] : ['Authorization' => "Bearer $token"]),
            ...$method === 'GET' ? [] : ['json' => (object) $body],
        ]);
    }

    /** @param array<string, mixed>|null $body */
    public function web(?string $user, string $method, string $path, ?array $body = null, array $headers = []): ResponseInterface
    {
        // Each request starts with the same cookies, also when an earlier one ended the session.
        $jar = $this->sessions[$user ?? 'guest'];
        $csrf = null;
        foreach ($jar as $cookie) {
            $csrf = str_starts_with($cookie->getName(), 'XSRF-TOKEN') ? rawurldecode($cookie->getValue()) : $csrf;
        }

        return (new Client)->request($method, $this->origins['web'].$path, [
            'http_errors' => false, 'allow_redirects' => false, 'timeout' => 60, 'cookies' => $path === '/login' ? $jar : clone $jar,
            'headers' => $headers + array_filter(['Accept' => 'text/html', 'X-XSRF-TOKEN' => $csrf]),
            ...$method === 'GET' ? [] : ['json' => (object) $body],
        ]);
    }

    /** Lets a new guest send requests that keep their cookies. @param Closure(Closure): mixed $visit gets a function with the parameters of web() after $user */
    public function browse(Closure $visit): void
    {
        $jar = new CookieJar;
        $send = function (string $method, string $path, ?array $body = null) use ($jar): ResponseInterface {
            $csrf = null;
            foreach ($jar as $cookie) {
                $csrf = str_starts_with($cookie->getName(), 'XSRF-TOKEN') ? rawurldecode($cookie->getValue()) : $csrf;
            }

            return (new Client)->request($method, $this->origins['web'].$path, ['http_errors' => false, 'allow_redirects' => false, 'timeout' => 60, 'cookies' => $jar,
                'headers' => array_filter(['Accept' => 'text/html', 'X-XSRF-TOKEN' => $csrf]), ...$method === 'GET' ? [] : ['json' => (object) $body]]);
        };
        $send('GET', '/login');
        $visit($send);
    }

    /** The end of the logs of both servers. */
    public function errors(): string
    {
        return implode("\n", array_map(fn (string $log): string => substr((string) file_get_contents($log), -4000), glob("$this->directory/*.log")));
    }

    /** @return list<string> */
    private function tables(): array
    {
        static $tables;

        return $tables ??= DB::table('pg_tables')->where('schemaname', 'public')->where('tablename', '!=', 'migrations')->orderBy('tablename')->pluck('tablename')->all();
    }

    private function start(string $database): void
    {
        $redis = 'redis://127.0.0.1:'.getenv('REDIS_PORT');
        $environment = [
            ...$this->world->goEnvironment(), 'APP_KEY' => config('app.key'), 'APP_URL' => 'http://coolify.test', 'COOLIFY_VERSION' => '4.7.13', 'SESSION_DRIVER' => 'database', 'DATABASE_URL' => LaravelGoDatabases::url($database),
            'COOLIFY_ROOT' => base_path(), 'COOLIFY_GO_ONLY' => 'true', 'COOLIFY_CLOUD' => 'false', 'COOLIFY_EXTENDED_API' => 'true', 'COOLIFY_API_EFFECTS' => 'true', 'COOLIFY_API_WRITES' => 'true',
            'COOLIFY_PROJECT_WRITES' => 'true', 'COOLIFY_GO_WEBHOOKS' => 'true', 'COOLIFY_GO_MCP' => 'true', 'COOLIFY_CACHE_URL' => "$redis/1", 'COOLIFY_QUEUE_URL' => "$redis/0",
            'REDIS_PREFIX' => 'pilot_database_', 'CACHE_PREFIX' => 'pilot_cache_', 'HORIZON_PREFIX' => 'pilot_horizon:', 'API_RATE_LIMIT' => '1000000', 'API_FAILED_REQUEST_RATE_LIMIT' => '0',
            'COOLIFY_STORAGE' => "{$this->world->directory}/storage", 'COOLIFY_PUBLIC' => "$this->directory/public", 'UI_STACK' => 'svelte',
            ...$this->settings,
        ];
        foreach (['api', 'web'] as $name) {
            $socket = stream_socket_server('tcp://127.0.0.1:0');
            $address = stream_socket_get_name($socket, false);
            fclose($socket);
            $port = substr(strrchr($address, ':'), 1);
            $command = $name === 'api' ? [getenv('LARAVEL_GO_COOLIFY'), 'api', '--port', $port] : [getenv('LARAVEL_GO_COOLIFY'), 'web'];
            // Nothing reads a pipe during the requests, so the log goes to a file.
            $command = ['sh', '-c', 'log=$1; shift; exec "$@" >"$log" 2>&1', 'sh', "$this->directory/$name.log", ...$command];
            $process = new Process($command, base_path(), $environment + ['COOLIFY_GO_WEB_LISTEN' => $address]);
            $process->setTimeout(null)->start();
            $this->servers[] = $process;
            $this->origins[$name] = "http://$address";
            $deadline = microtime(true) + 20;
            while (! ($connection = @fsockopen('127.0.0.1', (int) $port))) {
                if (! $process->isRunning() || microtime(true) > $deadline) {
                    throw new RuntimeException("The $name server did not start: ".$this->errors());
                }
                usleep(20_000);
            }
            fclose($connection);
        }
    }

    private function stop(): void
    {
        array_map(fn (Process $process) => $process->stop(2), $this->servers);
        $this->world->stop();
        (new Process(['rm', '-rf', '--', $this->directory]))->run();
    }
}
