<?php

use App\Jobs\MigrateServerToInstanceJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\GithubApp;
use App\Models\PrivateKey;
use App\Models\Server;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

/*
 * The transfer of server 1 to another instance. The complete bundle is compared in LaravelGoServerTransferTest; these
 * cases are the answers of the target, and the servers that cannot move.
 */
$target = 'https://93.184.216.34';
$import = fn (mixed ...$reply): array => ['match' => "POST $target/api/v1/servers/import", ...$reply];
$status = fn (mixed ...$reply): array => ['match' => "GET $target/api/v1/servers/store-server/transfer", ...$reply];
$claimed = ['status' => 201, 'body' => ['server_uuid' => 'store-server', 'claimed' => true, 'warnings' => ['From the target.'], 'checklist' => ['Open {target} ü', 7], 'server_url' => 'https://coolify-b.test/server/store-server']];
$migration = fn (array $result): array => $result['rows']['servers']['changed'][1]['server_metadata'][1]['migration'];
/** The export ID is random. */
$plain = function (array $result): array {
    $id = collect($result['outside']['http'])->pluck('body.bundle.export_id')->filter()->first();

    return $id === null ? $result : json_decode(str_replace($id, '<export>', json_encode($result)), true);
};
$ends = fn (string $status, string $line): Closure => function (array $result) use ($migration, $status, $line): void {
    expect($migration($result)['status'])->toBe($status)->and(end($migration($result)['log'])['message'])->toContain($line);
};
$case = fn (array $http, ?Closure $check, array $more = []): array => $more + ['job' => MigrateServerToInstanceJob::class,
    'args' => ['server' => ['model' => 'Server', 'id' => 1], 'targetUrl' => " $target/ ", 'targetToken' => ' Bearer 7|token '],
    'outcome' => 'done', 'http' => $http, 'env' => ['APP_URL' => 'http://localhost'], 'normalize' => $plain, 'check' => $check, 'before' => fn () => Cache::flush()];
$before = fn (Closure $change): array => ['before' => function () use ($change): void {
    Cache::flush();
    $change();
}];
$refused = fn (Closure $change, string $line): array => $case([$import(...$claimed)], function (array $result) use ($ends, $line): void {
    $ends('failed', $line)($result);
    expect($result['outside']['http'])->toBe([]);
}, $before($change));
/** The database refuses the result once, so the job itself fails. It also gives the export a known ID, which the target can name. */
$stopped = fn (array $http, Closure $check, array $more = []): array => $case($http, $check, [...$before(fn () => DB::unprepared(<<<'SQL'
    CREATE FUNCTION refuse_result() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
        IF NEW.server_metadata::jsonb #>> '{migration,error}' LIKE ANY (ARRAY['Server was imported%', 'A target%']) THEN RAISE EXCEPTION 'cannot store'; END IF;
        IF NEW.server_metadata::jsonb #>> '{migration,export_id}' IS NOT NULL THEN
            NEW.server_metadata = jsonb_set(NEW.server_metadata::jsonb, '{migration,export_id}', '"known"');
        END IF;
        RETURN NEW;
    END $$;
    CREATE TRIGGER refuse_result BEFORE UPDATE ON servers FOR EACH ROW EXECUTE FUNCTION refuse_result();
    SQL)), 'outcome' => 'failed', 'normalize' => function (array $result) use ($plain): array {
    $result = $plain($result);
    array_walk_recursive($result, function (mixed &$value): void {
        $value = is_string($value) ? preg_replace('/.*cannot store.*/s', '<refused>', $value) : $value;
    });

    return $result;
}, ...$more]);
$unclaimed = $import(status: 201, body: ['claimed' => false]);

return [
    'seed' => function (): void {
        $f = Fixtures::seed();
        foreach ([$f, $f->other] as $side) {
            $key = PrivateKey::factory()->create(['team_id' => $side->team->id]);
            DB::table('servers')->where('id', $side->server->id)->update(['private_key_id' => $key->id]);
        }
        DB::table('servers')->where('id', $f->server->id)->update(['server_metadata' => json_encode(['arch' => 'x86_64', 'migration' => ['status' => 'running', 'target_url' => 'https://93.184.216.34', 'started_at' => '2026-03-04T05:06:00+00:00',
            'log' => array_fill(0, 99, ['at' => '2026-03-04T05:06:00+00:00', 'level' => 'info', 'message' => 'Older line'])]])]);
    },
    'cases' => [
        'moves the server and stops managing it' => $case([$import(...$claimed)], function (array $result) use ($ends, $migration): void {
            $ends('succeeded', 'Transfer finished.')($result);
            expect($migration($result))->toMatchArray(['checklist' => ['Open {target} ü'], 'target_server_url' => 'https://coolify-b.test/server/store-server'])
                ->and($migration($result)['warnings'])->toContain('From the target.')
                ->and($result['rows']['server_settings']['changed'][1]['force_disabled'])->toBe([false, true])
                ->and($result['outside']['http'][0]['headers']['authorization'])->toBe('Bearer 7|token');
        }),
        'keeps its own steps and drops a link that is not a web address' => $case([$import(status: 200, body: ['claimed' => true, 'checklist' => [], 'warnings' => 'none', 'server_url' => 'javascript:alert(1)'])], fn (array $result) => expect($migration($result)['target_server_url'])->toBeNull()
            ->and($migration($result)['checklist'][0])->toContain('https://93.184.216.34/webhooks')),
        'keeps the server when the target did not take it' => $case([$import(status: 201, body: ['claimed' => false, 'warnings' => ['The host has another owner.', 'Second.']])], $ends('failed', 'Target warnings: The host has another owner. Second.')),
        'shows why the target refused the import' => $case([$import(status: 422, body: ['message' => 'The import failed, password=hunter22.', 'errors' => ['bundle' => ['x']]])], $ends('failed', 'Target import failed (HTTP 422): The import failed')),
        'shows the errors without a message' => $case([$import(status: 400, body: ['errors' => ['bundle' => ['Missing export_id.']]])], $ends('failed', '{"bundle":["Missing export_id."]}')),
        'shows an answer that is not JSON' => $case([$import(status: 302, body: '<h1>Login</h1>')], $ends('failed', '(HTTP 302): <h1>Login</h1>')),
        'needs a target that supports transfers' => $case([$import(status: 404, body: ['message' => 'Not found.'])], $ends('failed', 'does not support server transfer. Upgrade it')),
        // The export ID is random, so the target knows only another export, and then rejects the token.
        'asks again after a proxy timeout' => $case([$import(status: 504, body: 'Gateway'), $status(sequence: [['body' => ['transfer' => ['status' => 'claimed', 'export_id' => 'another']]], ['status' => 403]])], $ends('unknown', 'Target import failed (HTTP 504). This instance could not ask https://93.184.216.34 whether it imported the server.')),
        'stops asking when the target rejects the token' => $case([$import(status: 502, body: 'Bad'), $status(status: 401)], $ends('unknown', 'Target import failed (HTTP 502). This instance could not ask')),
        'reports a target that it cannot reach' => $case([$import(error: 'connect'), $status(status: 403)], $ends('unknown', 'Could not reach target instance at https://93.184.216.34/api/v1/servers/import: ')),
        'does not move a transferred server' => $refused(fn () => DB::table('servers')->where('id', 1)->update(['server_metadata' => json_encode(['transfer' => ['status' => 'transferred']])]), 'was already transferred to another instance.'),
        'waits for a running deployment' => $refused(fn () => ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::forceCreate(['application_id' => '1', 'deployment_uuid' => 'running', 'pull_request_id' => 0, 'status' => 'queued', 'server_id' => 1,
            'server_name' => 'store', 'application_name' => 'app', 'destination_id' => '1', 'commit' => 'HEAD', 'logs' => '[]'])), '1 deployment(s) on this server are queued or running.'),
        'does not move an application with more destinations' => $refused(fn () => DB::table('additional_destinations')->insert(['application_id' => 1, 'server_id' => 2, 'standalone_docker_id' => 2, 'status' => 'running']), 'use additional destinations'),
        'does not send a key of another team' => $refused(fn () => DB::table('applications')->where('id', 1)->update(['private_key_id' => PrivateKey::query()->where('team_id', Server::findOrFail(2)->team_id)->value('id')]), 'A private key used on this server does not belong to the server team.'),
        'does not send the server key of another team' => $refused(fn () => DB::table('servers')->where('id', 1)->update(['private_key_id' => PrivateKey::query()->where('team_id', Server::findOrFail(2)->team_id)->value('id')]), 'The server private key does not belong to the server team.'),
        'does not send a git source of another team' => $refused(function () {
            $app = GithubApp::forceCreate(['uuid' => 'foreign-github', 'name' => 'Foreign', 'team_id' => Server::findOrFail(2)->team_id, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com']);
            DB::table('applications')->where('id', 1)->update(['source_type' => GithubApp::class, 'source_id' => $app->id]);
        }, 'A git source used on this server does not belong to the server team.'),
        'does not move a resource in a project of another team' => $refused(fn () => DB::table('applications')->where('id', 1)->update(['environment_id' => Application::findOrFail(2)->environment_id]), 'belong to a project of another team.'),
        'refuses a private address of the target' => $case([$import(...$claimed)], $ends('failed', 'points to a local or private address'), ['args' => ['server' => ['model' => 'Server', 'id' => 1], 'targetUrl' => 'https://10.0.0.8', 'targetToken' => 't']]),
        'needs a token' => $case([$import(...$claimed)], $ends('failed', 'A target instance API token is required'), ['args' => ['server' => ['model' => 'Server', 'id' => 1], 'targetUrl' => $target, 'targetToken' => '  ']]),
        'a stopped job asks the target, which has the server' => $stopped([$unclaimed, $status(body: ['transfer' => ['status' => 'claimed', 'export_id' => 'known']])], fn (array $result) => expect($migration($result)['status'])->toBe('succeeded')
            ->and($result['rows']['server_settings']['changed'][1]['force_disabled'])->toBe([false, true])),
        'a stopped job asks the target, which does not have the server' => $stopped([$unclaimed, $status(body: ['transfer' => ['status' => 'claimed', 'export_id' => 'older']])], fn (array $result) => expect($migration($result))->toMatchArray(['status' => 'failed', 'error' => '<refused>'])),
        'a stopped job asks the target, which does not answer' => $stopped([$unclaimed, $status(status: 500)], fn (array $result) => expect($migration($result)['status'])->toBe('unknown')),
        'a stopped job without an export does not ask the target' => $stopped([$status(status: 500)], fn (array $result) => expect($result['outside']['http'])->toBe([])->and($migration($result)['status'])->toBe('failed'), ['args' => ['server' => ['model' => 'Server', 'id' => 1], 'targetUrl' => $target, 'targetToken' => '  ']]),
    ],
];
