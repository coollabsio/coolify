<?php

namespace Tests\Support\LaravelGoTransfer;

use App\Models\InstanceSettings;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use App\Services\ServerTransfer\ServerTransferExporter;
use Closure;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Once;
use RuntimeException;
use Symfony\Component\Process\Process;
use Tests\Support\LaravelGoDatabases;
use Tests\Support\LaravelGoQueue;
use Tests\Support\LaravelGoStubs\OutsideWorld;
use Tests\Support\LaravelGoWorker;
use Tests\Support\ServerTransferSnapshot;
use Tests\TestCase;

/**
 * Two Coolify instances with their own database and APP_KEY. PHP or Go exports the server of the source, and PHP or Go
 * imports the bundle on a fresh copy of the target.
 */
final class Instances
{
    private const TARGET_KEY = 'base64:dGhlLXRhcmdldC1oYXMtYW5vdGhlci1hcHAta2V5ISE=';

    private readonly string $sourceKey;

    private string $source;

    private string $target;

    public string $token;

    public string $server;

    /** @var array<string, string> path => content */
    private array $icons = [];

    /** @var list<string> */
    private array $databases = [];

    private function __construct(private readonly TestCase $test, public readonly OutsideWorld $world)
    {
        $this->sourceKey = config('app.key');
    }

    /**
     * @param  Closure(): Server  $seed  makes the server on the source
     * @param  (Closure(): void)|null  $prepare  makes records on the target
     */
    public static function start(TestCase $test, Closure $seed, ?Closure $prepare = null): self
    {
        $world = OutsideWorld::start(http: [['match' => 'POST https://93.184.216.34/api/v1/servers/import', 'status' => 201, 'body' => ['claimed' => true, 'warnings' => []]]]);
        $world->usePhp();
        $instances = new self($test, $world);
        $instances->images();

        $instances->source = $instances->clone(LaravelGoDatabases::template());
        InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true, 'fqdn' => 'https://coolify-a.test']);
        $instances->server = $seed()->uuid;
        foreach (Storage::disk('images')->allFiles() as $path) {
            $instances->icons[$path] = Storage::disk('images')->get($path);
        }

        $instances->useKey(self::TARGET_KEY);
        $instances->target = $instances->clone(LaravelGoDatabases::template());
        InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true, 'fqdn' => 'https://coolify-b.test']);
        $user = User::factory()->create();
        $team = Team::factory()->create();
        $team->members()->attach($user->id, ['role' => 'owner']);
        session(['currentTeam' => $team]);
        $instances->token = $user->createToken('transfer', ['*', 'read:sensitive'])->plainTextToken;
        $prepare && $prepare();

        return $instances;
    }

    /** @return array<string, array<string, array<string, mixed>>> the server on the source, see ServerTransferSnapshot */
    public function snapshot(): array
    {
        $this->useKey($this->sourceKey);
        LaravelGoDatabases::use($this->source);

        return ServerTransferSnapshot::take($this->server);
    }

    /** @return array<string, mixed> the bundle as the target gets it */
    public function export(string $runtime): array
    {
        $this->useKey($this->sourceKey);
        $database = $this->clone($this->source);
        $this->world->reset();
        $this->images();
        foreach ($this->icons as $path => $content) {
            Storage::disk('images')->put($path, $content);
        }
        $server = Server::query()->where('uuid', $this->server)->firstOrFail();
        if ($runtime === 'php') {
            $bundle = app(ServerTransferExporter::class)->export($server);

            return json_decode(json_encode($bundle, JSON_THROW_ON_ERROR), true);
        }
        LaravelGoWorker::connect();
        $env = $this->world->goEnvironment();
        LaravelGoWorker::push(['class' => 'App\Jobs\MigrateServerToInstanceJob', 'args' => ['server' => ['model' => 'Server', 'id' => $server->id], 'targetUrl' => 'https://93.184.216.34', 'targetToken' => '1|secret']], $env + ['COOLIFY_GO_JOBS' => 'MigrateServerToInstanceJob']);
        $log = LaravelGoWorker::once($env);
        LaravelGoQueue::clear();
        $sent = $this->world->transcript()['http'][0]['body']['bundle'] ?? null;
        if (! is_array($sent)) {
            throw new RuntimeException("Go sent no bundle: $log ".json_encode(DB::table('servers')->where('id', $server->id)->value('server_metadata')));
        }

        return $sent;
    }

    /**
     * Import the bundle on a fresh copy of the target, which stays the database of this process.
     *
     * @param  array<string, mixed>  $bundle
     * @param  array<string, mixed>  $options
     * @return array{status: int, body: array<string, mixed>}
     */
    public function import(string $runtime, array $bundle, array $options = []): array
    {
        $this->useKey(self::TARGET_KEY);
        $database = $this->clone($this->target);
        $this->world->reset();
        $this->images();
        LaravelGoWorker::connect();

        return $this->send($runtime, ['bundle' => $bundle] + $options);
    }

    /**
     * @param  array<string, mixed>  $body
     * @return array{status: int, body: array<string, mixed>}
     */
    public function send(string $runtime, array $body): array
    {
        $headers = ['Authorization' => "Bearer $this->token", 'Accept' => 'application/json', 'Content-Type' => 'application/json'];
        if ($runtime === 'php') {
            Cache::flush();
            app('auth')->forgetGuards();
            Server::flushIdentityMap();
            $response = $this->test->withHeaders($headers)->postJson('/api/v1/servers/import', $body);

            return ['status' => $response->status(), 'body' => $response->json()];
        }
        $process = new Process([getenv('LARAVEL_GO_COOLIFY'), 'api', '--request'], base_path(), $this->world->goEnvironment() + [
            'APP_KEY' => config('app.key'),
            'DATABASE_URL' => LaravelGoDatabases::url(config('database.connections.pgsql.database')),
            'COOLIFY_ROOT' => base_path(),
            'COOLIFY_VERSION' => config('constants.coolify.version'),
            'COOLIFY_CLOUD' => 'false',
            'COOLIFY_EXTENDED_API' => 'true',
            'COOLIFY_API_EFFECTS' => 'true',
            'COOLIFY_API_WRITES' => 'true',
            'REDIS_PREFIX' => config('database.redis.options.prefix'),
            'CACHE_PREFIX' => config('cache.prefix'),
            'HORIZON_PREFIX' => config('horizon.prefix'),
        ], json_encode(['method' => 'POST', 'path' => '/api/v1/servers/import', 'headers' => $headers, 'raw' => json_encode($body), 'now' => now()->toRfc3339String(true)], JSON_THROW_ON_ERROR), 60);
        $process->mustRun();
        $response = json_decode($process->getOutput(), true, flags: JSON_THROW_ON_ERROR);

        return ['status' => $response['status'], 'body' => json_decode($response['body'], true) + array_filter(['log' => trim($process->getErrorOutput())])];
    }

    public function stop(): void
    {
        $this->useKey($this->sourceKey);
        $this->world->stop();
        DB::purge('pgsql');
        array_map(LaravelGoDatabases::drop(...), $this->databases);
    }

    private function clone(string $database): string
    {
        $this->databases[] = $clone = LaravelGoDatabases::clone($database);
        LaravelGoDatabases::use($clone);
        Once::flush();
        Server::flushIdentityMap();

        return $clone;
    }

    private function images(): void
    {
        config(['filesystems.disks.images.root' => storage_path('app/images')]);
        Storage::forgetDisk('images');
    }

    private function useKey(string $key): void
    {
        config(['app.key' => $key]);
        app()->forgetInstance('encrypter');
        Crypt::clearResolvedInstance('encrypter');
    }
}
