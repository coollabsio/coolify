<?php

use App\Jobs\CheckTransferFinishStepsJob;
use App\Models\Application;
use App\Models\DnsProviderZone;
use App\Models\EnvironmentConfigLink;
use App\Models\GithubApp;
use App\Models\GithubRunnerConfig;
use App\Models\GitlabApp;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\Server;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

/** The steps of server 1, as "type:subject" or "type:subject" => status. The transfer was at 05:00 today. */
$steps = function (array $steps, ?Closure $also = null): Closure {
    return function () use ($steps, $also): void {
        $items = [];
        foreach ($steps as $key => $status) {
            [$key, $status] = is_int($key) ? [$status, 'pending'] : [$key, $status];
            [$type, $subject] = explode(':', $key, 2);
            $items[] = ['key' => $key, 'type' => $type, 'subject' => $subject, 'label' => "Step ü/$type", 'status' => $status, 'hint' => null, 'message' => 'old', 'details' => [], 'error' => 'old', 'link' => null, 'link_label' => null, 'checked_at' => null];
        }
        DB::table('servers')->where('id', 1)->update(['server_metadata' => json_encode(['arch' => 'x86_64', 'transfer' => ['status' => 'claimed', 'finish' => ['started_at' => '2026-03-04T05:00:00+00:00', 'finished_at' => null, 'finished_by' => null, 'skipped' => [], 'items' => $items]]])]);
        $also && $also();
    };
};
$case = fn (Closure $before, array $more = []): array => $more + ['job' => CheckTransferFinishStepsJob::class, 'args' => ['server' => ['model' => 'Server', 'id' => 1]], 'outcome' => 'done', 'before' => $before, 'env' => ['APP_URL' => 'http://localhost']];
$finish = fn (array $result): array => $result['rows']['servers']['changed'][1]['server_metadata'][1]['transfer']['finish'];
/** The state of each step after the job: "status message | error". */
$expects = fn (array $expected): Closure => fn (array $result) => expect(array_map(fn (array $item): string => $item['status'].' '.$item['message'].($item['error'] === null ? '' : " | {$item['error']}"), array_column($finish($result)['items'], null, 'key')))->toBe($expected);
$receive = fn (string $kind, string $uuid, string $time): bool => Cache::put("transfer-finish:webhook:$kind:$uuid", "2026-03-04T$time+00:00", 3600);

$now = ['Date' => 'Wed, 04 Mar 2026 05:06:07 GMT'];
$hook = fn (array $reply): array => ['http' => [['match' => 'GET https://api.github.com/app/hook/config', ...$reply]]];
$records = 'https://api.cloudflare.com/client/v4/zones/cf-zone/dns_records';
$remote = fn (?string $comment, array $more = []): array => ['success' => true, 'result' => $more + ['id' => 'cf-one', 'type' => 'A', 'name' => 'one.example.com', 'content' => '203.0.113.10', 'proxied' => false, 'ttl' => 1, 'comment' => $comment]];
$cloudflare = fn (mixed ...$reply): array => ['match' => "GET $records/cf-one", ...$reply];
$dns = fn (array $http, string $result, string $record = 'one'): array => ["dns_record:record-$record", $http, $result];
$cloudflareOk = 'ok This instance manages the record at Cloudflare.';
$cloudflareFails = 'action Cloudflare does not confirm the record. | The record changed at Cloudflare, or Cloudflare cannot be reached with the token.';
$digitalocean = 'https://api.digitalocean.com/v2/domains/example.com/records';

$cases = [
    'checks the connection and Sentinel, and leaves the other steps' => $case(
        $steps(['server_connection:server', 'sentinel:server' => 'action', 'previous_ssh_key:server', 'github_app_urls:app' => 'unchecked', 'domain:done.invalid' => 'done', 'dns_record:ok' => 'ok', 'other:x'], fn () => DB::table('servers')->update(['sentinel_updated_at' => '2026-03-04 05:03:09'])),
        ['check' => $expects([
            'server_connection:server' => 'ok This instance connects to the server over SSH.',
            'sentinel:server' => 'ok Sentinel sent data at 05:03.',
            'previous_ssh_key:server' => 'pending old | old',
            'github_app_urls:app' => 'unchecked old | old',
            'domain:done.invalid' => 'done old | old',
            'dns_record:ok' => 'ok old | old',
            'other:x' => 'action Coolify could not do this step. | Coolify cannot check this step. Do it by hand, then mark it as done.',
        ])],
    ),
    'connects as a user without root' => $case(
        $steps(['server_connection:server'], fn () => DB::table('servers')->where('id', 1)->update(['user' => 'deploy'])),
        ['check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain('deploy@10.0.0.1')],
    ),
    'reports a server that it cannot reach' => $case(
        $steps(['server_connection:server', 'sentinel:server'], fn () => DB::table('servers')->update(['sentinel_updated_at' => '2026-03-04 05:00:00'])),
        ['ssh' => [['match' => 'ls /', 'exit_code' => 255, 'stderr' => 'ssh: connect to host 10.0.0.1 port 22: Connection refused']], 'check' => $expects([
            'server_connection:server' => 'action This instance cannot connect to the server over SSH. | ssh: connect to host 10.0.0.1 port 22: Connection refused',
            'sentinel:server' => 'action No data from Sentinel since the transfer.',
        ])],
    ),
    'finds the webhooks that arrived after the transfer' => $case(
        $steps(['gitlab_webhook:lab', 'manual_webhook:new', 'manual_webhook:old', 'manual_webhook:none', 'manual_webhook:broken'], function () use ($receive) {
            $receive('gitlab_app', 'lab', '05:04:00');
            $receive('application', 'new', '05:00:01');
            $receive('application', 'old', '05:00:00');
            $receive('gitlab_app', 'none', '05:04:00');
        }),
        ['check' => $expects([
            'gitlab_webhook:lab' => 'ok A webhook arrived at 05:04.',
            'manual_webhook:new' => 'ok A webhook arrived at 05:00.',
            'manual_webhook:old' => 'action No webhook arrived since the transfer.',
            'manual_webhook:none' => 'action No webhook arrived since the transfer.',
            'manual_webhook:broken' => 'action No webhook arrived since the transfer.',
        ])],
    ),
    'finds the git sources of the applications' => $case(
        $steps(['git_source:store-application', 'git_source:public', 'git_source:private', 'git_source:refused', 'git_source:gitlab', 'git_source:shared', 'git_source:lost', 'git_source:deleted', 'git_source:unknown'], function () {
            $application = fn (string $uuid, ?string $class, int $id, array $more = []) => tap(Application::findOrFail(1)->replicate(['additional_servers_count', 'additional_networks_count']), fn (Application $copy) => $copy->forceFill($more + ['uuid' => $uuid, 'source_type' => $class, 'source_id' => $id])->saveQuietly());
            DB::table('applications')->where('id', 1)->update(['source_type' => null, 'source_id' => null]);
            $application('public', GithubApp::class, 21);
            $application('private', GithubApp::class, 20);
            $application('refused', GithubApp::class, 22);
            $application('gitlab', GitlabApp::class, 20);
            $application('shared', GitlabApp::class, 21);
            $application('lost', GithubApp::class, 99);
            $application('deleted', GithubApp::class, 21, ['deleted_at' => now()]);
        }),
        ['http' => [['match' => 'installations/99/access_tokens', 'status' => 201, 'body' => ['token' => 'secret-token']], ['match' => 'installations/98/access_tokens', 'status' => 404, 'headers' => $now, 'body' => ['message' => 'Not Found']]], 'check' => $expects([
            'git_source:store-application' => $none = 'action No git source on this instance, so deployments from git fail.',
            'git_source:public' => 'ok Uses Public.',
            'git_source:private' => 'ok Uses Hub.',
            'git_source:refused' => 'action GitHub App Refused cannot read the repository. | Failed to get installation token for Refused with error: GitHub App installation 98 was not found. Install the GitHub App again or update its installation ID.',
            'git_source:gitlab' => 'ok Uses Lab.',
            'git_source:shared' => 'ok Uses Shared lab. | For push-to-deploy, use a manual webhook if the system-wide App is registered on another instance.',
            'git_source:lost' => $none,
            'git_source:deleted' => $none,
            'git_source:unknown' => $none,
        ])],
    ),
    'finds the coolify.json link and the runners' => $case(
        $steps(['project_config:store-environment', 'project_config:other-environment', 'github_runners:config'], function () {
            EnvironmentConfigLink::factory()->create(['environment_id' => DB::table('environments')->where('uuid', 'store-environment')->value('id')]);
            GithubRunnerConfig::forceCreate(['uuid' => 'config', 'server_id' => 1, 'github_app_id' => 20, 'labels' => ['linux'], 'is_enabled' => true]);
        }),
        ['check' => $expects([
            'project_config:store-environment' => 'ok The environment is linked to coolify.json.',
            'project_config:other-environment' => 'action The environment is not linked to coolify.json on this instance.',
            'github_runners:config' => 'ok GitHub runners are enabled.',
        ])],
    ),
    'reports runners that are disabled' => $case($steps(['github_runners:config'], fn () => GithubRunnerConfig::forceCreate(['uuid' => 'config', 'server_id' => 1, 'github_app_id' => 20, 'labels' => ['linux'], 'is_enabled' => false]))),
    'reports runners that do not exist' => $case($steps(['github_runners:config'])),
    'reports domains that do not resolve' => $case(
        $steps(['domain:app.invalid', 'domain:10.0.0.1', 'domain:[::1]']),
        ['check' => $expects(array_fill_keys(['domain:app.invalid', 'domain:10.0.0.1', 'domain:[::1]'], 'action The domain does not resolve.'))],
    ),
    'finds a domain of the server' => $case(
        $steps(['domain:localhost'], fn () => DB::table('servers')->where('id', 1)->update(['ip' => '127.0.0.1'])),
        // PHP asks the DNS servers of this machine, which the test cannot replace.
        ['runtimes' => ['go'], 'check' => $expects(['domain:localhost' => 'ok The domain points to the server.'])],
    ),
    'reports a domain of another server' => $case(
        $steps(['domain:localhost']),
        ['runtimes' => ['go'], 'check' => fn (array $result) => expect($finish($result)['items'][0])->toMatchArray(['status' => 'action', 'message' => 'The domain points to another address.'])
            ->and($finish($result)['items'][0]['error'])->toStartWith('Resolves to 127.0.0.1')->toEndWith('; the server is 10.0.0.1. If a proxy or load balancer is in front, mark it as done.')],
    ),
    'tests the S3 storages' => $case(
        $steps(['s3_storage:good', 's3_storage:bad', 's3_storage:unknown']),
        ['http' => [
            ['match' => 'good.example.com', 'headers' => ['Content-Type' => 'application/xml'], 'body' => '<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><Name>bucket</Name><KeyCount>0</KeyCount><IsTruncated>false</IsTruncated></ListBucketResult>'],
            ['match' => 'bad.example.com', 'status' => 403, 'headers' => ['Content-Type' => 'application/xml'], 'body' => '<?xml version="1.0"?><Error><Code>AccessDenied</Code><Message>Access Denied.</Message></Error>'],
        ], 'normalize' => function (array $result): array {
            foreach ($result['outside']['http'] as &$request) {
                $request['headers'] = [];
            }

            return $result;
        }, 'check' => fn (array $result) => expect(array_column($finish($result)['items'], 'message', 'subject'))->toMatchArray([
            'good' => 'This instance can use the S3 storage.', 'bad' => 'This instance cannot use the S3 storage.', 'unknown' => 'The S3 storage does not exist on this instance anymore.',
        ])],
    ),
    'reports a storage that it cannot decrypt' => $case($steps(['s3_storage:good', 'sentinel:server'], fn () => DB::table('s3_storages')->where('uuid', 'good')->update(['secret' => 'broken'])), ['http' => []]),
    'changes only the list of a server without one' => $case(
        fn () => DB::table('servers')->where('id', 1)->update(['server_metadata' => null]),
        ['check' => fn (array $result) => expect($finish($result))->toBe(['last_checked_at' => '2026-03-04T05:06:07+00:00'])],
    ),
    'fails for a deleted server' => $case($steps(['sentinel:server'], fn () => DB::table('servers')->where('id', 1)->update(['deleted_at' => now()])), ['outcome' => 'failed']),
];

foreach ([
    'of this instance' => [$hook(['body' => ['url' => 'https://coolify.example.com/webhooks/source/github/events/']]), 'hub', 'ok GitHub sends webhooks to this instance.'],
    'of another instance' => [$hook(['body' => ['url' => 'https://old.example.com/hook']]), 'hub', 'action GitHub sends webhooks to another URL. | Current URL: https://old.example.com/hook'],
    'without a URL' => [$hook(['body' => ['content_type' => 'json']]), 'hub', 'action GitHub sends webhooks to another URL. | Current URL: none'],
    'that refuses the key' => [$hook(['status' => 401, 'headers' => $now, 'body' => ['message' => 'Bad credentials']]), 'hub', 'action GitHub cannot be asked with the App key. No webhook arrived since the transfer. | GitHub answered with HTTP 401: Bad credentials'],
    'with a broken answer' => [$hook(['status' => 502, 'headers' => $now, 'body' => '<html>']), 'hub', 'action GitHub cannot be asked with the App key. No webhook arrived since the transfer. | GitHub answered with HTTP 502: no details'],
    'with another time' => [$hook(['status' => 401, 'headers' => ['Date' => 'Wed, 04 Mar 2026 06:06:07 GMT'], 'body' => ['message' => 'Bad credentials']]), 'hub', null],
    'without a key' => [[], 'refused', null],
    'that refuses the key after a webhook' => [$hook(['status' => 401, 'headers' => $now, 'body' => ['message' => 'Bad credentials']]) + ['received' => true], 'hub', 'ok A webhook arrived at 05:05. | GitHub answered with HTTP 401: Bad credentials'],
    'that is gone' => [[], 'unknown', 'unchecked The GitHub App does not exist on this instance anymore.'],
] as $which => [$more, $app, $result]) {
    $cases["checks the webhook of a GitHub App $which"] = $case($steps(["github_app_webhook:$app"], function () use ($more, $app, $receive) {
        isset($more['received']) && $receive('github_app', 'hub', '05:05:00');
        $app === 'refused' && DB::table('github_apps')->where('id', 22)->update(['private_key_id' => null]);
    }), array_diff_key($more, ['received' => true]) + ($result === null ? [] : ['check' => $expects(["github_app_webhook:$app" => $result])]));
}

foreach ([
    'of this instance' => $dns([$cloudflare(body: $remote('managed-by: coolify default/record-one'))], $cloudflareOk),
    'of the previous instance' => $dns([$cloudflare(body: $remote('managed-by: coolify before/record-one')), ['match' => "PATCH $records/cf-one", 'body' => ['success' => true]]], $cloudflareOk),
    'that it may not change' => $dns([$cloudflare(body: $remote('managed-by: coolify before/record-one')), ['match' => "PATCH $records/cf-one", 'status' => 403]], $cloudflareFails),
    'that points to another address' => $dns([$cloudflare(body: $remote('managed-by: coolify before/record-one', ['content' => '203.0.113.99']))], $cloudflareFails),
    'with another comment' => $dns([$cloudflare(body: $remote('managed-by: coolify before/record-two'))], $cloudflareFails),
    'without a comment' => $dns([$cloudflare(body: $remote(null))], $cloudflareFails),
    'that is gone at the provider' => $dns([$cloudflare(status: 404)], $cloudflareFails),
    'of a provider with an error' => $dns([$cloudflare(status: 500)], $cloudflareFails),
    'that this instance does not own' => $dns([], 'action This instance does not own the record yet. | Until it owns the record, this instance does not change or delete it.', 'foreign'),
    'that this instance does not know' => $dns([], 'unchecked This instance does not track this record anymore.', 'unknown'),
    'of the previous instance at Hetzner' => $dns([
        ['match' => 'GET https://api.hetzner.cloud/v1/zones/2/rrsets/two/A', 'body' => ['rrset' => ['id' => 'two/A', 'name' => 'two', 'type' => 'A', 'ttl' => 300, 'records' => [['value' => '203.0.113.10', 'comment' => 'managed-by: coolify before/record-two']]]]],
        ['match' => '/actions/update_records', 'status' => 201, 'body' => ['action' => ['id' => 5, 'status' => 'success']]],
    ], 'ok This instance manages the record at Hetzner DNS.', 'two'),
    'of the previous instance at DigitalOcean' => $dns([
        ['match' => "GET $digitalocean/33", 'body' => ['domain_record' => ['id' => 33, 'type' => 'A', 'name' => 'three', 'data' => '203.0.113.10', 'ttl' => 300]]],
        ['match' => "GET $digitalocean?", 'body' => ['domain_records' => [['id' => 34, 'type' => 'TXT', 'name' => 'three', 'data' => 'managed-by: coolify before/record-three id=33', 'ttl' => 300]]]],
        ['match' => "PATCH $digitalocean/34", 'body' => ['domain_record' => ['id' => 34]]],
    ], 'ok This instance manages the record at DigitalOcean DNS.', 'three'),
] as $which => [$step, $http, $result]) {
    $cases["checks a DNS record $which"] = $case($steps([$step]), ['http' => $http, 'check' => $expects([$step => $result])]);
}

return [
    'seed' => function (): void {
        $f = Fixtures::seed();
        DB::table('instance_settings')->update(['fqdn' => 'https://coolify.example.com']);
        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $pem);
        $key = PrivateKey::forceCreate(['uuid' => 'app-key', 'name' => 'app', 'private_key' => $pem, 'team_id' => $f->team->id, 'is_git_related' => true]);
        $app = fn (int $id, string $uuid, string $name, array $more = []) => GithubApp::forceCreate($more + ['id' => $id, 'uuid' => $uuid, 'name' => $name, 'team_id' => $f->team->id, 'is_public' => false, 'private_key_id' => $key->id, 'app_id' => 1234, 'installation_id' => 99, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com']);
        $app(20, 'hub', 'Hub');
        $app(21, 'public', 'Public', ['is_public' => true, 'private_key_id' => null, 'app_id' => null, 'installation_id' => null]);
        $app(22, 'refused', 'Refused', ['installation_id' => 98]);
        foreach ([20 => ['Lab', false], 21 => ['Shared lab', true]] as $id => [$name, $shared]) {
            GitlabApp::forceCreate(['id' => $id, 'uuid' => "lab-$id", 'name' => $name, 'is_system_wide' => $shared, 'team_id' => $f->team->id, 'api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com']);
        }
        foreach (['good', 'bad'] as $name) {
            S3Storage::forceCreate(['uuid' => $name, 'name' => $name, 'type' => 's3', 'team_id' => $f->team->id, 'region' => 'eu', 'bucket' => 'bucket', 'key' => 'key', 'secret' => 'secret', 'endpoint' => "http://$name.example.com", 'is_usable' => $name === 'bad', 'unusable_email_sent' => true]);
        }
        foreach (['cloudflare' => ['cf-zone', ['one' => ['cf-one', true], 'foreign' => ['cf-two', false]]], 'hetzner' => ['2', ['two' => ['two/A/203.0.113.10', true]]], 'digitalocean' => ['example.com', ['three' => ['33', true]]]] as $provider => [$zone, $names]) {
            $token = IntegrationToken::forceCreate(['uuid' => "token-$provider", 'team_id' => $f->team->id, 'provider' => $provider, 'name' => $provider, 'token' => 'store-secret', 'capabilities' => ['dns']]);
            $zone = DnsProviderZone::forceCreate(['uuid' => "zone-$provider", 'integration_token_id' => $token->id, 'provider_zone_id' => $zone, 'name' => 'example.com']);
            foreach ($names as $name => [$id, $owned]) {
                ManagedDnsRecord::forceCreate(['uuid' => "record-$name", 'team_id' => $f->team->id, 'integration_token_id' => $token->id, 'dns_provider_zone_id' => $zone->id, 'provider_record_id' => $id, 'type' => 'A', 'name' => "$name.example.com", 'content' => '203.0.113.10', 'owned' => $owned]);
            }
        }
    },
    'cases' => $cases,
];
