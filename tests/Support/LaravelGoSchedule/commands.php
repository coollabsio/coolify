<?php

/*
 * The Artisan commands of the schedule. Each case fills the database and the storage, and then both runtimes start all
 * events of one minute.
 *
 * time: the minute. seed: rows. files: path below storage/app => [content, time]. http: rules of OutsideWorld.
 * lock: a lock that another process holds. env, config: settings of Go and of PHP. check: gets the deleted rows by table and the files that are left in PHP.
 */

use App\Models\Application;
use App\Models\DnsProviderZone;
use App\Models\EnvironmentConfigLink;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\Server;
use App\Models\ServiceDatabase;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandalonePostgresql;
use App\Models\Subscription;
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;
use App\Notifications\Server\Unreachable;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

/** Insert a row. Columns without a value and without a default get one that fits their type. */
$row = function (string $table, array $values): int {
    static $next = 5000;
    $values += ['id' => ++$next];
    foreach (DB::select("SELECT column_name AS name, data_type AS type FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = ? AND is_nullable = 'NO' AND column_default IS NULL", [$table]) as $column) {
        $values += [$column->name => match (true) {
            str_contains($column->type, 'int') => $next,
            str_starts_with($column->type, 'timestamp') => '2026-03-01 00:00:00',
            str_starts_with($column->type, 'json') => '{}',
            $column->type === 'boolean' => false,
            $column->type === 'uuid' => sprintf('00000000-0000-4000-8000-%012d', $next),
            default => "$table-$next",
        }];
    }
    // The parents of these rows do not matter.
    DB::statement('SET session_replication_role = replica');
    DB::table($table)->insert($values);
    DB::statement('SET session_replication_role = DEFAULT');

    return $values['id'];
};

$bucket = fn (array $values = []): S3Storage => S3Storage::forceCreate($values + ['id' => 70, 'uuid' => 'uploads', 'name' => 'Uploads', 'region' => 'us-east-1', 'key' => 'key', 'secret' => 'secret', 'bucket' => 'bucket', 'endpoint' => 'http://s3.example.com', 'team_id' => 0, 'is_usable' => true]);

$old = '2026-03-03 04:59:59';
$young = '2026-03-03 05:00:00';
[$first, $second, $third] = ['00000000-0000-4000-8000-000000000001', '00000000-0000-4000-8000-000000000002', '00000000-0000-4000-8000-000000000003'];
$marker = fn (string $id, array $values = []): string => json_encode($values + ['team_id' => 1, 'upload_id' => $id, 'storage_id' => 70, 'key' => "coolify-uploads/database-imports/1/$id/dump.sql", 'multipart_upload_id' => null, 'resource_uuid' => 'store-database', 'name' => 'dump.sql', 'size' => 1]);

return [
    'old rows' => [
        'time' => '2026-03-04 00:00:30',
        'seed' => function () use ($row): void {
            Fixtures::seed();
            foreach ([
                'failed_jobs' => ['failed_at', '2026-03-03 00:00:%02d', []],
                'activity_log' => ['created_at', '2026-01-03 00:00:%02d', []],
                'audit_events' => ['created_at', '2025-12-04 00:00:%02d', []],
                'application_deployment_queues' => ['created_at', '2026-01-03 00:00:%02d', ['status' => 'finished']],
                'scheduled_task_executions' => ['created_at', '2026-01-03 00:00:%02d', ['status' => 'success']],
                'scheduled_database_backup_executions' => ['created_at', '2026-01-03 00:00:%02d', ['status' => 'failed', 'filename' => null]],
                'github_runner_executions' => ['created_at', '2026-01-03 00:00:%02d', ['status' => 'completed']],
            ] as $table => [$column, $limit, $values]) {
                foreach ([29, 30, 31] as $second) {
                    $row($table, [$column => sprintf($limit, $second)] + $values);
                }
            }
            foreach (['queued', 'provisioning', 'idle', 'running', 'failed', 'cancelled', 'timed_out'] as $status) {
                $row('github_runner_executions', ['created_at' => '2025-01-01 00:00:00', 'status' => $status]);
            }
            foreach ([['failed', 'dump.sql'], ['success', null], ['running', null], ['failed', '']] as [$status, $file]) {
                $row('scheduled_database_backup_executions', ['created_at' => '2025-01-01 00:00:00', 'status' => $status, 'filename' => $file]);
            }
            // More than one batch.
            DB::statement("INSERT INTO failed_jobs (uuid, connection, queue, payload, exception, failed_at) SELECT 'job-' || n, 'redis', 'high', '{}', 'x', '2026-01-01' FROM generate_series(1, 2100) n");
            foreach ([-1, 0, 1] as $seconds) {
                DB::table('sessions')->insert(['id' => "session$seconds", 'payload' => 'x', 'last_activity' => now()->subMinutes((int) config('session.lifetime'))->getTimestamp() + $seconds]);
            }
        },
        'check' => fn (array $gone) => expect($gone)->toMatchArray(['activity_log' => 1, 'application_deployment_queues' => 1, 'audit_events' => 1, 'failed_jobs' => 2101, 'github_runner_executions' => 4, 'scheduled_database_backup_executions' => 1, 'scheduled_task_executions' => 1, 'sessions' => 1]),
    ],

    'servers that nobody repaired' => [
        'time' => '2026-03-04 00:00:30',
        'seed' => $unreachable = function (): void {
            $f = Fixtures::seed();
            $throttle = fn (int $id, string $notification = Unreachable::class) => DB::table('notification_throttles')->insert(['notifiable_type' => Server::class, 'notifiable_id' => $id, 'notification' => $notification, 'sent_at' => '2026-02-01 00:00:00']);
            foreach (['stuck' => [3, '2026-02-25 00:00:29'], 'recent' => [3, '2026-02-25 00:00:30'], 'twice' => [2, '2026-02-01 00:00:00'], 'silent' => [9, '2026-02-01 00:00:00'], 'trashed' => [9, '2026-02-01 00:00:00'], 'other' => [9, '2026-02-01 00:00:00']] as $name => [$count, $updated]) {
                $server = Server::factory()->create(['uuid' => "server-$name", 'team_id' => $f->team->id, 'ip' => '10.0.1.'.ord($name)]);
                $name === 'silent' || $throttle($server->id, $name === 'other' ? 'App\Notifications\Server\Reachable' : Unreachable::class);
                DB::table('servers')->where('id', $server->id)->update(['unreachable_count' => $count, 'updated_at' => $updated, 'deleted_at' => $name === 'trashed' ? now() : null]);
            }
            $throttle(0);
            DB::table('servers')->where('id', 0)->update(['unreachable_count' => 9, 'updated_at' => '2026-01-01 00:00:00']);
        },
        'files' => ['ssh/keys/id.root@server-stuck' => ['key', $young], 'ssh/keys/id.root@server-recent' => ['key', $young]],
        'check' => fn (array $gone, array $files) => expect($files)->toContain('ssh/keys/id.root@server-recent')->not->toContain('ssh/keys/id.root@server-stuck'),
    ],

    'servers that nobody repaired on Coolify Cloud' => [
        'time' => '2026-03-04 00:00:30',
        'seed' => $unreachable,
        'config' => ['constants.coolify.self_hosted' => false],
        'files' => ['versions.json' => ['{"stable":{"coolify":{"version":"1.0.0"}}}', $old]],
        'http' => [['match' => 'versions.json', 'body' => ['stable' => ['coolify' => ['version' => '99.0.0'], 'helper' => ['version' => '1.0.99'], 'traefik' => ['v3.6' => '3.6.99']]]]],
        'check' => fn () => expect(Server::where('uuid', 'server-stuck')->value('ip'))->toBe('1.2.3.4'),
    ],

    'expired tokens' => [
        'time' => '2026-03-04 05:00:30',
        'seed' => function () use ($row): void {
            Fixtures::seed();
            foreach ([null, '2026-03-04 04:00:29', '2026-03-04 04:00:30', '2027-01-01 00:00:00'] as $expires) {
                $row('personal_access_tokens', ['tokenable_type' => User::class, 'tokenable_id' => User::value('id'), 'name' => $expires ?? 'forever', 'expires_at' => $expires, 'abilities' => '["read"]', 'created_at' => '2020-01-01 00:00:00']);
            }
        },
        'check' => fn (array $gone) => expect($gone)->toMatchArray(['personal_access_tokens' => 1]),
    ],

    'staged uploads' => [
        'lock' => 'database-import:busy',
        'time' => '2026-03-04 05:00:00',
        'seed' => function () use ($bucket, $row): void {
            Fixtures::seed();
            $bucket();
            $bucket(['id' => 71, 'uuid' => 'foreign', 'team_id' => 1]);
            foreach (['waiting' => 'queued', 'running' => 'in_progress', 'cancelled' => 'cancelled-by-user', 'far' => 'finished'] as $name => $status) {
                $row('application_deployment_queues', ['deployment_uuid' => $name, 'status' => $status, 'application_id' => '1', 'created_at' => '2026-03-04 00:00:00']);
            }
        },
        'files' => [
            "upload/imports/1/one/$first/restore" => ['x', $old],
            "upload/imports/1/one/$second/restore" => ['x', $young],
            "upload/imports/1/one/$third/restore" => ['x', $old],
            "upload/imports/1/one/$third/notes" => ['x', $young],
            "upload/imports/2/two/$first/restore" => ['x', $old],
            "upload/imports/2/busy/$first/restore" => ['x', $old],
            'upload/1/three/restore' => ['x', $old],
            'upload/1/four/restore' => ['x', $young],
            'upload/2/five/restore' => ['x', $old],
            'upload/2/busy/restore' => ['x', $old],
            'upload/six/restore' => ['x', $old],
            'upload/seven/restore' => ['x', $young],
            'upload/busy/restore' => ['x', $old],
            "upload/s3-imports/1/$first.json" => [$marker($first), $old],
            "upload/s3-imports/1/$second.json" => [$marker($second), $young],
            "upload/s3-imports/1/$third.json" => [$marker($third, ['multipart_upload_id' => 'part/1 +=']), $old],
            "upload/s3-imports/2/$first.json" => [$marker($first), $old],
            "upload/s3-imports/3/$first.json" => [$marker($first, ['team_id' => 3]), $old],
            "upload/s3-imports/4/$first.json" => [$marker($first, ['team_id' => 4, 'key' => "coolify-uploads/database-imports/4/$first/dump.sql", 'storage_id' => 71]), $old],
            "upload/s3-imports/5/$first.json" => [$marker($first, ['team_id' => 5, 'key' => "coolify-uploads/database-imports/5/$first/down.sql"]), $old],
            "upload/s3-imports/6/$first.json" => [$marker($first, ['team_id' => 6, 'key' => "coolify-uploads/database-imports/6/$first/dump.sql", 'resource_uuid' => 'busy']), $old],
            'upload/s3-imports/7/broken.json' => ['{', $old],
            "upload/static-archives/1/$first/archive" => ['x', $old],
            "upload/static-archives/1/$second/archive" => ['x', $young],
            "upload/static-archives/2/$first/s3.json" => [json_encode(['s3_storage_id' => 70, 'key' => 'coolify-uploads/static-archives/2/site']), $old],
            "upload/static-archives/3/$first/s3.json" => [json_encode(['s3_storage_id' => 70, 'key' => 'coolify-uploads/static-archives/2/other-team']), $old],
            "upload/static-archives/4/$first/s3.json" => [json_encode(['s3_storage_id' => 70, 'key' => 'coolify-uploads/static-archives/4/down']), $old],
            'applications/store-application/static-archives/waiting' => ['x', $old],
            'applications/store-application/static-archives/running.json' => ['{}', $old],
            'applications/store-application/static-archives/cancelled' => ['x', $old],
            'applications/store-application/static-archives/never' => ['x', $young],
            'applications/store-application/static-archives/far.json' => [json_encode(['s3_storage_id' => 70, 'key' => 'coolify-uploads/static-archives/1/far', 'sha' => 'x']), $old],
            'applications/store-application/static-archives/foreign.json' => [json_encode(['s3_storage_id' => 70, 'key' => 'coolify-uploads/static-archives/9/foreign', 'sha' => 'x']), $old],
            'applications/deleted/static-archives/lost' => ['x', $old],
            'applications/deleted/docker-compose.yml' => ['x', $old],
        ],
        'http' => [['match' => 'down', 'status' => 403, 'body' => '<Error><Code>AccessDenied</Code><Message>No</Message></Error>'], ['match' => 'http://s3.example.com', 'status' => 204]],
        'check' => fn (array $gone, array $files) => expect($files)
            ->toContain("upload/imports/1/one/$second/restore", "upload/imports/1/one/$third/restore", "upload/imports/2/busy/$first/restore", 'upload/1/four/restore', 'upload/2/busy/restore', 'upload/seven/restore', 'upload/busy/restore', "upload/s3-imports/1/$second.json", "upload/s3-imports/5/$first.json", "upload/s3-imports/6/$first.json", 'applications/store-application/static-archives/waiting', 'applications/store-application/static-archives/running.json', 'applications/deleted/docker-compose.yml')
            ->not->toContain('upload/2/five')->not->toContain('upload/six')->not->toContain("upload/s3-imports/1/$first.json")->not->toContain("upload/s3-imports/1/$third.json")
            ->not->toContain("upload/imports/1/one/$first")->not->toContain('upload/imports/2/two')->not->toContain("upload/static-archives/4/$first")->not->toContain('applications/deleted/static-archives/lost')->not->toContain('applications/store-application/static-archives/far.json'),
    ],

    // PHP reads the time of the system for the parts, so these files are far from the limit.
    'parts of uploads' => [
        'time' => '2026-03-04 05:00:00',
        'seed' => fn () => Fixtures::seed(),
        'files' => [
            'chunks/abcd/rest/1.part' => ['x', '2026-01-01 00:00:00'], 'chunks/abcd/rest/2.part' => ['x', '2026-01-01 00:00:00'],
            'chunks/efgh/rest/1.part' => ['x', '2026-01-01 00:00:00'], 'chunks/efgh/rest/2.part' => ['x', '2090-01-01 00:00:00'],
            'chunks/ijkl/rest/1.part' => ['x', '2026-01-01 00:00:00'], 'chunks/ijkl/notes.txt' => ['x', '2026-01-01 00:00:00'],
            'chunks/old.part' => ['x', '2026-01-01 00:00:00'], 'chunks/old.partial' => ['x', '2026-01-01 00:00:00'], 'other/old.part' => ['x', '2026-01-01 00:00:00'],
        ],
        'check' => fn (array $gone, array $files) => expect($files)->toContain('chunks', 'chunks/efgh/rest/2.part', 'chunks/ijkl/notes.txt', 'chunks/old.partial', 'other/old.part')
            ->not->toContain('chunks/abcd')->not->toContain('chunks/ijkl/rest')->not->toContain('chunks/efgh/rest/1.part')->not->toContain('chunks/old.part'),
    ],

    'stuck revisions of coolify.json' => [
        'time' => '2026-03-04 05:05:30',
        'seed' => function () use ($row): void {
            $f = Fixtures::seed();
            $link = EnvironmentConfigLink::factory()->create(['uuid' => 'link', 'environment_id' => $f->environment->id, 'pending_pushed_at' => '2026-03-04 05:03:29', 'pending_commit_sha' => 'abc', 'pending_held_deployments' => ['store-application', 'gone']]);
            $suspended = EnvironmentConfigLink::factory()->create(['uuid' => 'suspended', 'environment_id' => $f->other->environment->id, 'suspended_at' => now(), 'pending_pushed_at' => '2026-03-04 05:03:30']);
            $lost = EnvironmentConfigLink::factory()->create(['uuid' => 'lost', 'environment_id' => $f->elsewhere->environments()->value('id'), 'pending_pushed_at' => '2026-03-04 05:00:00']);
            $held = json_encode([['application_uuid' => 'store-application', 'commit_sha' => 'abc'], ['application_uuid' => 'gone', 'commit_sha' => null]]);
            foreach ([
                [$link, 'applying', '2026-03-04 04:50:29', 'push'], [$link, 'applying', '2026-03-04 04:50:30', 'push'], [$link, 'applying', '2026-03-04 04:00:00', 'api'],
                [$link, 'planned', '2026-03-04 04:50:29', 'push'], [$link, 'planned', '2026-03-04 04:50:30', 'push'], [$link, 'failed', '2026-03-04 04:00:00', 'push'],
                [$suspended, 'planned', '2026-03-04 04:00:00', 'push'], [$suspended, 'applying', '2026-03-04 04:00:00', 'push'], [$lost, 'waiting_approval', '2026-03-04 04:00:00', 'push'],
            ] as $n => [$of, $status, $time, $trigger]) {
                $row('environment_config_revisions', ['id' => 100 + $n, 'uuid' => "revision-$n", 'link_id' => $of->id, 'status' => $status, 'trigger' => $trigger, 'started_at' => $time, 'updated_at' => $time, 'created_at' => $time, 'plan' => '{"changes":[]}', 'format_version' => 1, 'held_deployments' => $held]);
            }
        },
        'check' => fn () => expect(DB::table('environment_config_revisions')->where('error', 'Apply did not finish.')->count())->toBe(3),
    ],

    'DNS records of deleted resources' => [
        'time' => '2026-03-04 05:00:30',
        'seed' => function (): void {
            $f = Fixtures::seed();
            $f->application->forceFill(['fqdn' => 'https://used.example.com'])->saveQuietly();
            $f->other->application->forceFill(['fqdn' => 'https://foreign.example.com'])->saveQuietly();
            $token = IntegrationToken::forceCreate(['uuid' => 'cloudflare', 'team_id' => $f->team->id, 'provider' => 'cloudflare', 'name' => 'Cloudflare', 'token' => 'secret', 'capabilities' => ['dns']]);
            $zone = DnsProviderZone::forceCreate(['uuid' => 'zone', 'integration_token_id' => $token->id, 'provider_zone_id' => 'cf-zone', 'name' => 'example.com']);
            $trashed = Application::factory()->create($f->location + ['uuid' => 'trashed']);
            DB::table('applications')->where('id', $trashed->id)->update(['deleted_at' => '2026-03-04 04:59:00']);
            foreach (['gone' => [999], 'trashed' => [$trashed->id, 999], 'used' => [999], 'foreign' => [999], 'live' => [$f->application->id, 999], 'hand' => [999], 'changed' => [999], 'down' => [999], 'old' => [], 'young' => []] as $name => $references) {
                $record = ManagedDnsRecord::forceCreate(['uuid' => "managed-$name", 'team_id' => $f->team->id, 'integration_token_id' => $token->id, 'dns_provider_zone_id' => $zone->id, 'provider_record_id' => "cf-$name", 'type' => 'A', 'name' => "$name.example.com", 'content' => '203.0.113.10', 'owned' => $name !== 'hand', 'created_at' => $name === 'young' ? '2026-03-04 04:00:31' : '2026-03-04 04:00:30']);
                foreach ($references as $id) {
                    $record->references()->create(['resource_type' => Application::class, 'resource_id' => $id]);
                }
            }
        },
        'http' => [
            ...array_map(fn (string $name): array => ['match' => "GET https://api.cloudflare.com/client/v4/zones/cf-zone/dns_records/cf-$name", 'body' => ['success' => true, 'result' => ['id' => "cf-$name", 'name' => "$name.example.com", 'type' => 'A', 'content' => $name === 'changed' ? '192.0.2.1' : '203.0.113.10', 'comment' => "managed-by: coolify default/managed-$name", 'proxied' => false, 'ttl' => 1]]], ['gone', 'trashed', 'changed', 'old']),
            ['match' => 'cf-down', 'status' => 500],
            ['match' => 'DELETE https://api.cloudflare.com/client/v4/zones/cf-zone/dns_records/', 'body' => ['success' => true]],
        ],
        'check' => fn (array $gone) => expect($gone)->toMatchArray(['managed_dns_records' => 6]),
    ],

    'stuck resources' => [
        'time' => '2026-03-04 03:17:00',
        'seed' => function () use ($row): void {
            $f = Fixtures::seed();
            $databases = array_values(array_diff(Fixtures::databaseKinds(), ['postgresql']));
            $place = function (string $name, array $location) use ($f): void {
                Application::factory()->create($location + ['uuid' => "app-$name", 'name' => "app $name"]);
                $f->service->replicate()->forceFill(['uuid' => "service-$name", 'name' => "service $name", ...array_diff_key($location, ['server_id' => 1])])->save();
                foreach (Fixtures::databaseKinds() as $kind) {
                    Fixtures::database((object) ['name' => $name, 'location' => $location], $kind);
                }
            };
            $place('trashed', $f->location);
            $place('homeless', $f->location);
            $place('unplaced', $f->location);
            $place('serverless', $f->location);
            $tables = ['applications', 'services', ...DB::table('information_schema.tables')->where('table_schema', 'public')->where('table_name', 'like', 'standalone_%')->where('table_name', '!=', 'standalone_dockers')->pluck('table_name')->all()];
            DB::statement('SET session_replication_role = replica');
            foreach ($tables as $table) {
                DB::table($table)->where('uuid', 'like', '%trashed%')->update(['deleted_at' => '2026-03-04 03:16:00']);
                DB::table($table)->where('uuid', 'like', '%homeless%')->update(['environment_id' => 9999]);
                DB::table($table)->where('uuid', 'like', '%unplaced%')->update(['destination_id' => 9999] + ($table === 'services' ? ['server_id' => 9999] : []));
            }
            // The server of this destination is in the trash for less than a day.
            $server = Server::factory()->create(['uuid' => 'server-young', 'team_id' => $f->team->id, 'ip' => '10.0.0.7']);
            $destination = $server->standaloneDockers()->value('id');
            foreach ($tables as $table) {
                DB::table($table)->where('uuid', 'like', '%serverless%')->update(['destination_id' => $destination] + ($table === 'services' ? ['server_id' => $server->id] : []));
            }
            DB::table('servers')->where('id', $server->id)->update(['deleted_at' => '2026-03-03 03:17:00']);

            // This one waits for more than a day, with a resource that still runs on it.
            $server = Server::factory()->create(['uuid' => 'server-old', 'team_id' => $f->team->id, 'ip' => '10.0.0.8']);
            Application::factory()->create(['uuid' => 'app-old', 'environment_id' => $f->environment->id, 'destination_id' => $server->standaloneDockers()->value('id'), 'destination_type' => $f->location['destination_type']]);
            DB::table('servers')->where('id', $server->id)->update(['deleted_at' => '2026-03-03 03:16:59']);
            $down = Server::factory()->create(['uuid' => 'server-down', 'team_id' => $f->team->id, 'ip' => '10.0.0.9']);
            $down->settings->update(['is_reachable' => false]);

            $homeless = Application::where('uuid', 'app-homeless')->value('id');
            $trashed = Application::withTrashed()->where('uuid', 'app-trashed')->value('id');
            foreach (['1' => $f->application->id, '2' => $trashed, '3' => 9999] as $n => $id) {
                $row('application_deployment_queues', ['application_id' => (string) $id, 'deployment_uuid' => "deployment-$n", 'status' => 'finished', 'created_at' => '2026-03-04 00:00:00']);
                $row('application_previews', ['uuid' => "preview-$n", 'application_id' => $id, 'pull_request_id' => $n]);
            }
            $row('application_previews', ['uuid' => 'preview-trashed', 'application_id' => $f->application->id, 'pull_request_id' => 9, 'deleted_at' => '2026-03-04 00:00:00']);

            $service = DB::table('services')->where('uuid', 'service-trashed')->value('id');
            foreach (['live' => $f->service->id, 'trashed' => $service, 'gone' => 9999] as $name => $id) {
                foreach (['service_applications', 'service_databases'] as $table) {
                    $row($table, ['uuid' => "$table-$name", 'name' => $name, 'service_id' => $id]);
                    $row($table, ['uuid' => "$table-$name-deleted", 'name' => "$name deleted", 'service_id' => $id, 'deleted_at' => '2026-03-01 00:00:00']);
                }
                $row('scheduled_tasks', ['uuid' => "task-service-$name", 'service_id' => $id, 'application_id' => null, 'enabled' => false]);
            }
            foreach (['live' => $f->application->id, 'trashed' => $trashed, 'gone' => 9999] as $name => $id) {
                $row('service_databases', ['uuid' => "compose-$name", 'name' => $name, 'service_id' => null, 'application_id' => $id]);
                $row('scheduled_tasks', ['uuid' => "task-application-$name", 'service_id' => null, 'application_id' => $id, 'enabled' => false]);
            }
            $row('scheduled_tasks', ['uuid' => 'task-nothing', 'service_id' => null, 'application_id' => null, 'enabled' => false]);

            $backup = fn (string $type, mixed $id): int => $row('scheduled_database_backups', ['database_type' => $type, 'database_id' => $id, 'enabled' => false, 'frequency' => 'daily', 'team_id' => $f->team->id]);
            foreach (['store-database', 'trashed-postgresql', 'homeless-postgresql', 'unplaced-postgresql', 'serverless-postgresql'] as $uuid) {
                $backup(StandalonePostgresql::class, StandalonePostgresql::withTrashed()->where('uuid', $uuid)->value('id'));
            }
            $backup(StandalonePostgresql::class, 9999);
            $backup('App\\Models\\Unknown', 1);
            foreach (ServiceDatabase::withTrashed()->pluck('id') as $id) {
                $backup(ServiceDatabase::class, $id);
            }
            DB::statement('SET session_replication_role = DEFAULT');
        },
        'check' => fn (array $gone) => expect($gone)->toHaveKeys(['application_deployment_queues', 'scheduled_tasks', 'scheduled_database_backups', 'service_applications', 'service_databases', 'servers', 'applications']),
    ],

    'teams without members and servers' => [
        'time' => '2026-03-04 03:17:00',
        'seed' => function () use ($bucket, $row): void {
            $f = Fixtures::seed();
            foreach (['empty' => 60, 'with a server' => 61, 'with a used source' => 62, 'after' => 63] as $name => $id) {
                Team::factory()->create(['id' => $id, 'name' => $name, 'avatar_path' => "avatars/$id.jpg", 'avatar_storage_type' => $id === 62 ? null : 'local']);
                $key = PrivateKey::factory()->create(['uuid' => "key-$id", 'team_id' => $id, 'name' => "Key $id"]);
                foreach ([GithubApp::class, GitlabApp::class, GiteaApp::class] as $class) {
                    foreach ([true, false] as $shared) {
                        $class::forceCreate(['uuid' => class_basename($class).($shared ? '-shared-' : '-').$id, 'name' => "Source $id", 'team_id' => $id, 'is_system_wide' => $shared, 'api_url' => 'https://git.example.com', 'html_url' => 'https://git.example.com', 'is_public' => false]);
                    }
                }
                Tag::create(['name' => "tag-$id", 'team_id' => $id]);
                SharedEnvironmentVariable::forceCreate(['key' => 'SHARED', 'value' => 'secret', 'type' => 'team', 'team_id' => $id]);
                $bucket(['id' => 100 + $id, 'uuid' => "bucket-$id", 'team_id' => $id, 'is_usable' => false]);
                $row('image_scan_policies', ['scope_type' => Team::class, 'scope_id' => $id]);
                $row('image_scan_ignores', ['team_id' => $id]);
                $row('personal_access_tokens', ['tokenable_type' => User::class, 'tokenable_id' => $f->user->id, 'name' => "Token $id", 'team_id' => (string) $id, 'abilities' => '["read"]']);
            }
            Server::factory()->create(['uuid' => 'server-61', 'team_id' => 61, 'ip' => '10.0.0.61', 'private_key_id' => PrivateKey::where('uuid', 'key-61')->value('id')]);
            $f->application->forceFill(['source_type' => GitlabApp::class, 'source_id' => GitlabApp::where('uuid', 'GitlabApp-62')->value('id')])->saveQuietly();
        },
        'files' => ['images/avatars/60.jpg' => ['x', $young], 'images/avatars/61.jpg' => ['x', $young], 'images/avatars/62.jpg' => ['x', $young]],
        // The team with a used source stops the step, so the team after it stays too.
        'check' => fn (array $gone) => expect(Team::whereIn('id', [60, 61, 62, 63])->pluck('id')->all())->toBe([61, 62, 63])->and($gone['personal_access_tokens'])->toBe(2),
    ],

    'helper containers on Coolify Cloud' => [
        'time' => '2026-03-04 03:17:00',
        'seed' => function (): void {
            $f = Fixtures::seed();
            Subscription::factory()->create(['team_id' => $f->team->id, 'stripe_invoice_paid' => true]);
            Subscription::factory()->create(['team_id' => $f->other->team->id, 'stripe_invoice_paid' => false]);
        },
        'config' => ['constants.coolify.self_hosted' => false],
        'files' => [],
    ],
];
