<?php

namespace Tests\Golden\Support;

use App\Actions\Database\StartDatabase;
use App\Enums\ApplicationDeploymentStatus;
use App\Helpers\SslHelper;
use App\Jobs\ApplicationDeploymentJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDocker;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\Team;
use App\Models\User;
use Carbon\CarbonImmutable;
use Closure;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\Client\Request;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Schema;
use Illuminate\Support\Sleep;
use Symfony\Component\Yaml\Yaml;
use Throwable;

/**
 * The PHP adapter of the golden tests: fixture -> database state -> operation -> recorded transcript.
 *
 * A fixture describes the state before the operation in API and UI field names, with fixed ids,
 * passwords, versions and time. The adapter creates every row with its fixed id at creation time, so
 * the model hooks use the fixed values. It runs the operation through its real entry point, records
 * every process (all remote transports end in the Process facade) and every outbound HTTP request,
 * and returns a stack-neutral document.
 *
 * Another stack keeps tests/Fixtures/golden/ and rewrites only this class. GoldenDecoder,
 * GoldenNormalizer and GoldenComparator are pure and can be ported line by line.
 *
 * Fixture (tests/Fixtures/golden/<area>/<case>.yaml):
 *   operation       registry key: database.start, application.deploy (see operation())
 *   now             the fixed time of the run
 *   versions        coolify, helper (also the helper version that the instance fetched)
 *   team            name (default Golden Team)
 *   server          uuid, name, ip, user (root or a non-root user), port, proxy, settings (server setting fields)
 *   build_server    uuid, name, ip, user: a build server of the team (server role build); set the application setting
 *                   is_build_server_enabled to build on it
 *   destination     network (default coolify)
 *   project         uuid, name, environment
 *   projects        [{uuid, name, environment, databases: [<database>]}]: other projects of the team, with their
 *                   standalone databases (same fields as database)
 *   members         [{email, role, access}]: other users of the team; access is the list of access grants
 *                   ([{scope, uuid, levels}]) of a member
 *   database        type (postgresql, mysql, mariadb, mongodb, redis, keydb, dragonfly, clickhouse), uuid, and
 *                   the fields of the database API (name, image, passwords, *_conf, enable_ssl, is_public,
 *                   public_port, limits_*), plus environment_variables: [{key, value}]
 *   application     uuid, name, and the fields of the application API (build_pack, git_repository, git_branch,
 *                   domains, ports_exposes, docker_registry_image_name, docker_registry_image_tag,
 *                   dockerfile_location, limits_*, health_check_*, ...), plus settings: the application setting
 *                   fields (is_preserve_repository_enabled, is_pr_deployments_public_enabled, ...)
 *   deployment      uuid, commit (default HEAD), pull_request_id (default 0), is_webhook (default false),
 *                   restart_only (default false): the queued deployment that application.deploy runs
 *   preview         uuid, pull_request_id, pull_request_html_url, and the other fields of a preview deployment
 *                   (fqdn empty: Coolify generates it from the preview URL template)
 *   server_replies  [{match, stdout, stderr, exit_code, duration}]: the first reply whose match is a substring of the
 *                   command or its stdin answers (host: only calls to the server with that address); other calls succeed with
 *                   no output. A list as stdout answers
 *                   the calls in turn, and its last item answers all later calls. duration: the seconds that
 *                   the call takes (moves the fixed time forward)
 *   sleeps_move_time  true: each sleep of the operation moves the fixed time forward (default false)
 *   http_replies    [{match, status, body}]: match is a substring of "<METHOD> <url>"
 *   compare         exact (default) or semantic
 *   variants        name => overrides; each variant is its own case <case>-<name>. Maps merge by key,
 *                   other values replace.
 *
 * Expected output (tests/Fixtures/golden/<area>/expected/<case>.yaml):
 *   calls   in order: {via: batch, host, script} | {via: stdin, host, command, input} | {via: scp, host, upload}
 *           | {via: local, command, input}. A written file is <file <path>> in the script.
 *   files   '<host>:<path>' => the last content written; 'helper:<path>' is a file in the deployment helper
 *           container (written through docker exec)
 *   http    [{method, url, body}]
 *   error   null, the error that the user sees, or the exception class and message. For application.deploy:
 *           null when the deployment finished, else '<status>: <last log line>'
 */
final class GoldenHarness
{
    private const DATABASE_TYPES = [
        'postgresql' => StandalonePostgresql::class,
        'mysql' => StandaloneMysql::class,
        'mariadb' => StandaloneMariadb::class,
        'mongodb' => StandaloneMongodb::class,
        'redis' => StandaloneRedis::class,
        'keydb' => StandaloneKeydb::class,
        'dragonfly' => StandaloneDragonfly::class,
        'clickhouse' => StandaloneClickhouse::class,
    ];

    /** A fixed host key, so no command fetches the key of the server first. */
    private const SSH_HOST_KEY = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl';

    /** @var list<array{command: string, input: ?string, uploads: array<string, string>}> */
    private array $processes = [];

    /** @var list<array{method: string, url: string, body?: string}> */
    private array $requests = [];

    private bool $recording = false;

    /** @var array<int, int> the last answered call of each server reply with a list as stdout */
    private array $replyCalls = [];

    /**
     * @param  array<string, mixed>  $fixture
     */
    private function __construct(private readonly array $fixture) {}

    /**
     * Fixture cases of one area: one case per file, plus one per entry under `variants:`.
     *
     * @return array<string, array{0: string, 1: ?string}> case name => [fixture path, variant]
     */
    public static function cases(string $area): array
    {
        $cases = [];
        foreach (glob(self::fixtureDirectory($area).'/*.yaml') as $path) {
            $name = pathinfo($path, PATHINFO_FILENAME);
            $cases[$name] = [$path, null];
            foreach (array_keys(Yaml::parseFile($path)['variants'] ?? []) as $variant) {
                $cases["{$name}-{$variant}"] = [$path, $variant];
            }
        }

        return $cases;
    }

    public static function fixtureDirectory(string $area): string
    {
        return dirname(__DIR__, 2)."/Fixtures/golden/{$area}";
    }

    /**
     * Compares the document with expected/<case>.yaml next to the fixtures.
     *
     * exact: the YAML text of the whole document. semantic: YAML and JSON files parsed, one line per
     * difference (for a stack that writes the same files with other quoting or key order). Select it
     * with `compare: semantic` in the fixture or GOLDEN_COMPARE=semantic.
     * UPDATE_GOLDEN_SNAPSHOTS=1 writes the expected file. A missing expected file is written locally
     * and fails in CI.
     *
     * @param  array<string, mixed>  $document
     */
    public static function assertMatchesExpected(array $document, string $area, string $case, string $mode = 'exact'): void
    {
        $actual = Yaml::dump($document, 12, 2, Yaml::DUMP_MULTI_LINE_LITERAL_BLOCK | Yaml::DUMP_EMPTY_ARRAY_AS_SEQUENCE | Yaml::DUMP_COMPACT_NESTED_MAPPING);
        $expectedPath = self::fixtureDirectory($area)."/expected/{$case}.yaml";

        if (getenv('UPDATE_GOLDEN_SNAPSHOTS') || ! file_exists($expectedPath)) {
            if (! getenv('UPDATE_GOLDEN_SNAPSHOTS') && getenv('CI')) {
                test()->fail("Missing expected file {$expectedPath}. Run UPDATE_GOLDEN_SNAPSHOTS=1 locally and commit it.");
            }
            @mkdir(dirname($expectedPath), 0755, true);
            file_put_contents($expectedPath, $actual);
        }

        if ((getenv('GOLDEN_COMPARE') ?: $mode) === 'semantic') {
            expect(GoldenComparator::semanticDifferences(Yaml::parseFile($expectedPath), Yaml::parse($actual)))->toBe([]);

            return;
        }

        expect($actual)->toBe(file_get_contents($expectedPath));
    }

    /**
     * Loads a fixture with its variant merged in (maps merge by key, all other values replace).
     *
     * @return array<string, mixed>
     */
    public static function load(string $path, ?string $variant = null): array
    {
        $fixture = Yaml::parseFile($path);
        $overrides = $variant === null ? [] : ($fixture['variants'][$variant] ?? throw new \InvalidArgumentException("Unknown variant {$variant} in {$path}"));
        unset($fixture['variants']);

        return self::merge($fixture, $overrides);
    }

    /**
     * Runs the fixture and returns the golden document.
     *
     * @param  array<string, mixed>  $fixture
     * @return array<string, mixed>
     */
    public static function run(array $fixture): array
    {
        return (new self($fixture))->execute();
    }

    /**
     * Only creates the rows of an application fixture, for a runtime that runs the deployment itself. Returns the ID
     * of the queued deployment.
     *
     * @param  array<string, mixed>  $fixture
     */
    public static function seedDeployment(array $fixture): int
    {
        $harness = new self($fixture);
        $server = $harness->createServer();
        $harness->createBuildServer($server);
        $harness->createOtherProjects($server);
        $harness->createMembers($server);

        return $harness->createApplicationDeployment($server)->id;
    }

    /**
     * @return array<string, mixed>
     */
    private function execute(): array
    {
        $this->fakeTransports();
        config([
            'constants.coolify.version' => $this->fixture['versions']['coolify'] ?? '4.0.0-golden',
            'constants.coolify.helper_version' => $this->fixture['versions']['helper'] ?? '1.0.0-golden',
            'constants.ssh.mux_enabled' => false,
        ]);
        test()->travelTo(CarbonImmutable::parse($this->fixture['now']));

        $server = $this->createServer();
        $buildServer = $this->createBuildServer($server);
        $this->createOtherProjects($server);
        $this->createMembers($server);
        $resource = match (true) {
            isset($this->fixture['database']) => $this->createDatabase($server),
            isset($this->fixture['application']) => $this->createApplicationDeployment($server),
            default => null,
        };
        $operation = $this->operation($this->fixture['operation'], $resource);

        $error = null;
        $this->recording = true;
        try {
            $result = $operation();
            if (is_string($result)) {
                $error = $result;
            }
        } catch (Throwable $e) {
            $error = class_basename($e).': '.$e->getMessage();
        }
        $this->recording = false;

        $transcript = GoldenNormalizer::normalize(
            GoldenDecoder::decode($this->processes, array_filter([
                $server->ip => $server->name,
                $buildServer?->ip => $buildServer?->name,
            ])),
            $this->generatedIds(),
        );

        return [
            'operation' => $this->fixture['operation'],
            'calls' => $transcript['calls'],
            'files' => $transcript['files'],
            'http' => $this->requests,
            'error' => $error,
        ];
    }

    /**
     * The registry of operations: key => the entry point that the user action calls.
     */
    private function operation(string $key, ?Model $resource): Closure
    {
        return match ($key) {
            'database.start' => fn () => StartDatabase::run($resource->fresh()),
            'application.deploy' => fn () => $this->deployApplication($resource),
            default => throw new \InvalidArgumentException("Unknown golden operation {$key}"),
        };
    }

    private function createServer(): Server
    {
        InstanceSettings::forceCreate(['id' => 0, 'helper_version' => $this->fixture['versions']['helper'] ?? '1.0.0-golden']);
        $fixture = $this->fixture['server'];

        $team = Team::forceCreate(['name' => $this->fixture['team']['name'] ?? 'Golden Team', 'personal_team' => false]);
        $key = PrivateKey::factory()->create(['team_id' => $team->id]);

        $server = new Server;
        $server->forceFill([
            'uuid' => $fixture['uuid'],
            'name' => $fixture['name'],
            'ip' => $fixture['ip'],
            'user' => $fixture['user'] ?? 'root',
            'port' => $fixture['port'] ?? 22,
            'team_id' => $team->id,
            'private_key_id' => $key->id,
        ])->save();
        $server->proxy->set('type', $fixture['proxy'] ?? 'TRAEFIK');
        $server->save();
        $server->settings->forceFill([
            'is_reachable' => true,
            'is_usable' => true,
            'ssh_host_key' => self::SSH_HOST_KEY,
            ...$fixture['settings'] ?? [],
        ])->saveQuietly();

        // A validated server has a CA certificate for database SSL.
        SslHelper::generateSslCertificate(commonName: 'Coolify CA Certificate', serverId: $server->id, isCaCertificate: true, validityDays: 10 * 365);

        $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
        if (isset($this->fixture['destination']['network'])) {
            $destination->forceFill(['network' => $this->fixture['destination']['network']])->save();
        }

        return $server->fresh();
    }

    /**
     * A build server of the team of the deployment server, with the private key of that server.
     */
    private function createBuildServer(Server $server): ?Server
    {
        $fixture = $this->fixture['build_server'] ?? null;
        if ($fixture === null) {
            return null;
        }

        $buildServer = new Server;
        $buildServer->forceFill([
            'uuid' => $fixture['uuid'],
            'name' => $fixture['name'],
            'ip' => $fixture['ip'],
            'user' => $fixture['user'] ?? 'root',
            'port' => $fixture['port'] ?? 22,
            'team_id' => $server->team_id,
            'private_key_id' => $server->private_key_id,
        ])->save();
        $buildServer->settings->forceFill([
            'server_role' => 'build',
            'is_build_server' => true,
            'is_reachable' => true,
            'is_usable' => true,
            'ssh_host_key' => self::SSH_HOST_KEY,
        ])->saveQuietly();

        return $buildServer->fresh();
    }

    /**
     * @param  array{uuid: string, name: string, environment?: string}|null  $projectFixture
     */
    private function createEnvironment(Server $server, ?array $projectFixture = null): Environment
    {
        $projectFixture ??= $this->fixture['project'];
        $project = new Project;
        $project->forceFill(['uuid' => $projectFixture['uuid'], 'name' => $projectFixture['name'], 'team_id' => $server->team_id])->save();
        $environmentName = $projectFixture['environment'] ?? 'production';

        return Environment::query()->where('project_id', $project->id)->where('name', $environmentName)->first()
            ?? Environment::forceCreate(['name' => $environmentName, 'project_id' => $project->id]);
    }

    /**
     * The application and its queued deployment, as the Deploy button or POST /api/v1/deploy leaves them.
     */
    private function createApplicationDeployment(Server $server): ApplicationDeploymentQueue
    {
        $environment = $this->createEnvironment($server);
        $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();

        $attributes = $this->fixture['application'];
        // The API field `domains` is the fqdn column.
        if (array_key_exists('domains', $attributes)) {
            $attributes['fqdn'] = $attributes['domains'];
            unset($attributes['domains']);
        }
        $settings = $attributes['settings'] ?? [];
        $variables = $attributes['environment_variables'] ?? [];
        $fileStorages = $attributes['file_storages'] ?? [];
        unset($attributes['settings'], $attributes['environment_variables'], $attributes['file_storages']);

        $application = new Application;
        $application->forceFill([
            'git_repository' => '',
            'git_branch' => '',
            ...$attributes,
            'environment_id' => $environment->id,
            'destination_id' => $destination->id,
            'destination_type' => $destination->getMorphClass(),
        ])->save();
        if ($settings !== []) {
            $application->settings->forceFill($settings)->save();
        }
        foreach ($variables as $variable) {
            EnvironmentVariable::create([
                ...$variable,
                'resourceable_type' => Application::class,
                'resourceable_id' => $application->id,
            ]);
        }
        foreach ($fileStorages as $fileStorage) {
            LocalFileVolume::withoutEvents(fn () => LocalFileVolume::forceCreate([
                ...$fileStorage,
                'resource_type' => Application::class,
                'resource_id' => $application->id,
            ]));
        }

        if (isset($this->fixture['preview'])) {
            $preview = new ApplicationPreview;
            $preview->forceFill([...$this->fixture['preview'], 'application_id' => $application->id])->save();
        }

        return ApplicationDeploymentQueue::create([
            'application_id' => $application->id,
            'deployment_uuid' => $this->fixture['deployment']['uuid'],
            'commit' => $this->fixture['deployment']['commit'] ?? 'HEAD',
            'pull_request_id' => $this->fixture['deployment']['pull_request_id'] ?? 0,
            'is_webhook' => $this->fixture['deployment']['is_webhook'] ?? false,
            'restart_only' => $this->fixture['deployment']['restart_only'] ?? false,
            'status' => ApplicationDeploymentStatus::QUEUED->value,
            'server_id' => $server->id,
            'destination_id' => $destination->id,
        ]);
    }

    /**
     * Runs the deployment job as the queue worker does: handle(), and failed() when it throws.
     * Jobs and notifications that the deployment dispatches are not run.
     */
    private function deployApplication(ApplicationDeploymentQueue $deployment): ?string
    {
        Queue::fake();
        Notification::fake();
        Sleep::fake(syncWithCarbon: (bool) ($this->fixture['sleeps_move_time'] ?? false));

        $job = new ApplicationDeploymentJob($deployment->id);
        try {
            $job->handle();
        } catch (Throwable $e) {
            $job->failed($e);
        }

        $deployment->refresh();
        if ($deployment->status === ApplicationDeploymentStatus::FINISHED->value) {
            return null;
        }
        // The last line that the user sees in the deployment log.
        $lastLine = collect(json_decode((string) $deployment->logs, true) ?: [])->where('hidden', false)->last();

        return $deployment->status.': '.trim((string) data_get($lastLine, 'output'));
    }

    private function createOtherProjects(Server $server): void
    {
        foreach ($this->fixture['projects'] ?? [] as $projectFixture) {
            $environment = $this->createEnvironment($server, $projectFixture);
            foreach ($projectFixture['databases'] ?? [] as $database) {
                $this->createDatabase($server, $database, $environment);
            }
        }
    }

    private function createMembers(Server $server): void
    {
        foreach ($this->fixture['members'] ?? [] as $member) {
            $user = User::forceCreate(['name' => $member['email'], 'email' => $member['email'], 'password' => bcrypt('golden')]);
            $server->team->members()->attach($user->id, [
                'role' => $member['role'] ?? 'member',
                'access' => isset($member['access']) ? json_encode($member['access']) : null,
            ]);
        }
    }

    /**
     * @param  array<string, mixed>|null  $attributes
     */
    private function createDatabase(Server $server, ?array $attributes = null, ?Environment $environment = null): Model
    {
        $environment ??= $this->createEnvironment($server);
        $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();

        $attributes ??= $this->fixture['database'];
        $class = self::DATABASE_TYPES[$attributes['type']] ?? throw new \InvalidArgumentException("Unknown database type {$attributes['type']}");
        $variables = $attributes['environment_variables'] ?? [];
        unset($attributes['type'], $attributes['environment_variables']);

        /** @var Model $database */
        $database = new $class;
        $database->forceFill([
            ...$attributes,
            'environment_id' => $environment->id,
            'destination_id' => $destination->id,
            'destination_type' => $destination->getMorphClass(),
        ])->save();

        foreach ($variables as $variable) {
            EnvironmentVariable::create([
                ...$variable,
                'resourceable_type' => $class,
                'resourceable_id' => $database->id,
            ]);
        }

        return $database;
    }

    private function fakeTransports(): void
    {
        $replies = $this->fixture['server_replies'] ?? [];
        Process::fake(function (PendingProcess $process) use ($replies) {
            $command = is_array($process->command) ? implode(' ', $process->command) : (string) $process->command;
            $input = is_string($process->input) ? $process->input : null;
            if (! $this->recording) {
                return Process::result();
            }
            $this->processes[] = ['command' => $command, 'input' => $input, 'uploads' => $this->uploads($command)];

            foreach ($replies as $index => $reply) {
                $toHost = ! isset($reply['host']) || str_contains($command, '@'.escapeshellarg($reply['host']).' ');
                if ($toHost && str_contains($command."\n".$input, $reply['match'])) {
                    $stdout = $reply['stdout'] ?? '';
                    if (is_array($stdout)) {
                        $call = $this->replyCalls[$index] = ($this->replyCalls[$index] ?? -1) + 1;
                        $stdout = $stdout[min($call, count($stdout) - 1)];
                    }
                    if (isset($reply['duration'])) {
                        test()->travel((int) $reply['duration'])->seconds();
                    }

                    return Process::result(output: $stdout, errorOutput: $reply['stderr'] ?? '', exitCode: $reply['exit_code'] ?? 0);
                }
            }

            return Process::result();
        });

        $httpReplies = $this->fixture['http_replies'] ?? [];
        Http::fake(function (Request $request) use ($httpReplies) {
            if ($this->recording) {
                $this->requests[] = array_filter(['method' => $request->method(), 'url' => $request->url(), 'body' => $request->body()], fn ($value) => $value !== '');
            }
            foreach ($httpReplies as $reply) {
                if (str_contains($request->method().' '.$request->url(), $reply['match'])) {
                    return Http::response($reply['body'] ?? '', $reply['status'] ?? 200);
                }
            }

            return Http::response('', 200);
        });
    }

    /**
     * scp deletes its local temporary file after the call, so read it while the process runs.
     *
     * @return array<string, string>
     */
    private function uploads(string $command): array
    {
        if (! preg_match('/(?:^|\s)scp\s/', $command) || ! str_contains($command, ' -- ')) {
            return [];
        }
        $source = GoldenDecoder::shellWords(substr($command, strpos($command, ' -- ') + 4))[0] ?? '';

        return is_file($source) ? [$source => (string) file_get_contents($source)] : [];
    }

    /**
     * Ids that model hooks generated: every uuid in the database that the fixture does not contain.
     *
     * @return list<string>
     */
    private function generatedIds(): array
    {
        $fixtureText = Yaml::dump($this->fixture, 20);
        $ids = [];
        foreach (Schema::getTableListing() as $table) {
            if (Schema::hasColumn($table, 'uuid')) {
                foreach (DB::table($table)->whereNotNull('uuid')->pluck('uuid') as $uuid) {
                    if (! str_contains($fixtureText, (string) $uuid)) {
                        $ids[] = (string) $uuid;
                    }
                }
            }
        }

        return $ids;
    }

    /**
     * @param  array<string, mixed>  $base
     * @param  array<string, mixed>  $overrides
     * @return array<string, mixed>
     */
    private static function merge(array $base, array $overrides): array
    {
        foreach ($overrides as $key => $value) {
            $base[$key] = is_array($value) && ! array_is_list($value) && is_array($base[$key] ?? null) && ! array_is_list($base[$key])
                ? self::merge($base[$key], $value)
                : $value;
        }

        return $base;
    }
}
