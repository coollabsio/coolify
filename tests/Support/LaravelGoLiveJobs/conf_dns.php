<?php

use App\Events\DnsRecordConfigurationFinished;
use App\Jobs\CheckDomainDnsJob;
use App\Jobs\ConfigureDnsRecordJob;
use App\Jobs\ReleaseManagedDnsRecordsJob;
use App\Jobs\ReleaseRemovedDnsHostnamesJob;
use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\DnsProviderZone;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use App\Models\ServiceApplication;
use App\Services\Dns\ManagedDnsHostnameLock;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Event;
use Tests\Support\LaravelGoStubs\DnsServer;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

$records = 'https://api.cloudflare.com/client/v4/zones/cf-zone/dns_records';
$comment = fn (string $uuid): string => "managed-by: coolify default/$uuid";
$remote = fn (string $id, string $name, string $content, ?string $comment = null): array => compact('id', 'name', 'content', 'comment') + ['type' => 'A', 'proxied' => false, 'ttl' => 1];
$list = fn (array ...$found): array => ['match' => "GET $records?", 'body' => ['success' => true, 'result' => $found]];
$one = fn (string $id, array $found): array => ['match' => "GET $records/$id", 'body' => ['success' => true, 'result' => $found]];
$created = ['match' => "POST $records", 'body' => ['success' => true, 'result' => ['id' => 'cf-new']]];
$deleted = ['match' => "DELETE $records/", 'body' => ['success' => true]];

// The event reaches the browser without a queue, so the test stores it as a row.
$listen = function (?Closure $also = null): Closure {
    return function () use ($also): void {
        Event::forget(DnsRecordConfigurationFinished::class);
        Event::listen(DnsRecordConfigurationFinished::class, fn (DnsRecordConfigurationFinished $event) => DB::table('activity_log')->insert(['log_name' => 'event', 'description' => 'finished', 'properties' => json_encode(get_object_vars($event)), 'created_at' => now(), 'updated_at' => now()]));
        app()->bind(ManagedDnsHostnameLock::class, fn () => new ManagedDnsHostnameLock(waitSeconds: 0));
        $also && $also();
    };
};
$lock = fn (string $hostname): Closure => fn () => Cache::lock(ManagedDnsHostnameLock::key(1, $hostname), 300)->get();
$configure = fn (array $args = []): array => ['job' => ConfigureDnsRecordJob::class, 'args' => $args + ['teamId' => 1, 'zoneId' => 1, 'resourceType' => Application::class, 'resourceId' => 1, 'hostname' => 'app.example.com', 'content' => '203.0.113.10', 'onlyUnusedHostname' => false], 'before' => $listen()];
$removed = fn (array $hostnames, array $args = []): array => ['job' => ReleaseRemovedDnsHostnamesJob::class, 'args' => $args + ['resourceType' => Application::class, 'resourceId' => 1, 'teamId' => 1, 'hostnames' => $hostnames], 'before' => $listen()];
$gone = ['job' => ReleaseManagedDnsRecordsJob::class, 'args' => ['resourceType' => Application::class, 'resourceId' => 999], 'before' => $listen()];
$check = fn (array $args = [], string $servers = DnsServer::ADDRESS, ?Closure $also = null): array => [
    'job' => CheckDomainDnsJob::class,
    'args' => $args + ['resource' => ['model' => 'Application', 'id' => 1], 'statusKey' => 'https://a.test', 'url' => 'https://server.test/path', 'server' => ['model' => 'Server', 'id' => 1], 'expectedIp' => '203.0.113.10', 'checkId' => 'check-1', 'skipForMultipleServers' => false],
    'before' => function () use ($servers, $also): void {
        DB::table('instance_settings')->update(['is_dns_validation_enabled' => true, 'custom_dns_servers' => $servers]);
        str_contains($servers, DnsServer::ADDRESS) && DnsServer::start();
        $also && $also();
    },
    'outcome' => 'done',
];
$event = fn (string ...$text): Closure => fn (array $result) => expect(json_encode($result['rows']['activity_log'] ?? null, JSON_UNESCAPED_SLASHES))->toContain(...$text);
$status = fn (string ...$text): Closure => fn (array $result) => expect(json_encode($result['rows']['applications']['changed'][1]['domain_dns_statuses'] ?? null, JSON_UNESCAPED_SLASHES))->toContain(...$text);

return [
    // These jobs must change nothing.
    'idle' => [
        'keeps the record of a hostname that is used again',
        'ignores the hostnames of a deleted resource',
        'ignores an unknown resource type',
        'ignores the result of an older check',
        'ignores a removed domain',
        'ignores an address that the server no longer has',
        'ignores a preview that no longer uses the hostname',
        'ignores a deleted preview',
    ],
    'seed' => function (): void {
        $f = Fixtures::seed();
        $token = IntegrationToken::forceCreate(['uuid' => 'store-cloudflare', 'team_id' => $f->team->id, 'provider' => 'cloudflare', 'name' => 'Cloudflare', 'token' => 'store-secret', 'capabilities' => ['dns'], 'metadata' => ['proxied_dns' => true]]);
        $zone = DnsProviderZone::forceCreate(['id' => 1, 'uuid' => 'store-zone', 'integration_token_id' => $token->id, 'provider_zone_id' => 'cf-zone', 'name' => 'example.com']);
        $f->server->settings->forceFill(['public_ipv4' => '203.0.113.10'])->saveQuietly();
        $statuses = ['https://a.test' => ['status' => 'checking', 'check_id' => 'check-1'], 'https://b.test' => ['status' => 'ok', 'message' => 'Fine']];
        $f->application->forceFill(['fqdn' => 'https://app.example.com', 'domain_dns_statuses' => $statuses])->saveQuietly();
        ApplicationPreview::forceCreate(['uuid' => 'store-preview', 'application_id' => $f->application->id, 'pull_request_id' => 7, 'pull_request_html_url' => 'https://git.example.com/7', 'fqdn' => 'https://pr-7.example.com', 'domain_dns_statuses' => $statuses]);
        ServiceApplication::forceCreate(['id' => 1001, 'uuid' => 'store-web', 'name' => 'web', 'service_id' => $f->service->id, 'fqdn' => 'https://svc.example.com', 'domain_dns_statuses' => $statuses]);
        $f->other->application->forceFill(['fqdn' => 'https://taken.example.com'])->saveQuietly();
        foreach (['old' => true, 'taken' => true, 'hand' => false, 'svc' => true] as $name => $owned) {
            $record = ManagedDnsRecord::forceCreate(['uuid' => "managed-$name", 'team_id' => $f->team->id, 'integration_token_id' => $token->id, 'dns_provider_zone_id' => $zone->id, 'provider_record_id' => "cf-$name", 'type' => 'A', 'name' => "$name.example.com", 'content' => '203.0.113.10', 'owned' => $owned]);
            foreach ([$f->application->id, 999] as $id) {
                $record->references()->create(['resource_type' => Application::class, 'resource_id' => $id]);
            }
        }
        // Only the deleted application uses this record.
        $record = ManagedDnsRecord::forceCreate(['uuid' => 'managed-last', 'team_id' => $f->team->id, 'integration_token_id' => $token->id, 'dns_provider_zone_id' => $zone->id, 'provider_record_id' => 'cf-last', 'type' => 'A', 'name' => 'last.example.com', 'content' => '203.0.113.10', 'owned' => true]);
        $record->references()->create(['resource_type' => Application::class, 'resource_id' => 999]);
    },

    'cases' => [
        'creates a record' => $configure() + ['http' => [$list(), $created], 'outcome' => 'done', 'check' => $event('DNS record added for app.example.com.', 'Cloudflare')],
        'creates a record for a preview' => $configure(['resourceType' => ApplicationPreview::class, 'hostname' => 'pr-7.example.com']) + ['http' => [$list(), $created], 'outcome' => 'done'],
        'stores a conflict of a preview' => $configure(['resourceType' => ApplicationPreview::class, 'hostname' => 'pr-7.example.com']) + ['http' => [$list($remote('cf-1', 'pr-7.example.com', '198.51.100.7', 'by hand'))], 'outcome' => 'done', 'check' => $event('198.51.100.7', 'proposed')],
        'ignores an address that the server no longer has' => $configure(['content' => '203.0.113.99']) + ['outcome' => 'done'],
        'ignores a preview that no longer uses the hostname' => $configure(['resourceType' => ApplicationPreview::class, 'hostname' => 'pr-8.example.com']) + ['outcome' => 'done'],
        'ignores a deleted preview' => $configure(['resourceType' => ApplicationPreview::class, 'resourceId' => 999, 'hostname' => 'pr-7.example.com']) + ['outcome' => 'done'],
        'creates a record without a resource' => $configure(['resourceType' => null, 'resourceId' => null, 'hostname' => 'server.example.com']) + ['http' => [$list(), $created], 'outcome' => 'done'],
        'adopts a record with the same address' => $configure() + ['http' => [$list($remote('cf-1', 'app.example.com', '203.0.113.10'))], 'outcome' => 'done'],
        'reports a conflict' => $configure() + ['http' => [$list($remote('cf-1', 'app.example.com', '198.51.100.7', 'by hand'))], 'outcome' => 'done', 'check' => $event('198.51.100.7', 'proposed')],
        'replaces an unused record of Coolify' => $configure(['hostname' => 'old.example.com']) + [
            'http' => [$list($remote('cf-old', 'old.example.com', '198.51.100.7', $comment('managed-old'))), ['match' => "PATCH $records/cf-old", 'body' => ['success' => true]]], 'outcome' => 'done', 'check' => $event('DNS record replaced for old.example.com.'),
        ],
        'keeps the record that a hostname of another team uses' => $configure(['hostname' => 'taken.example.com']) + ['http' => [$list($remote('cf-taken', 'taken.example.com', '198.51.100.7', $comment('managed-taken')))], 'outcome' => 'done'],
        'refuses a used hostname without access on the whole team' => $configure(['hostname' => 'taken.example.com', 'onlyUnusedHostname' => true]) + ['http' => [$list(), $created], 'outcome' => 'done', 'check' => $event('You need write access on the whole team')],
        'reports an error of the provider' => $configure() + ['http' => [['match' => 'GET', 'status' => 403]], 'outcome' => 'done', 'check' => $event('Edit permission')],
        'reports a private address' => $configure(['content' => '10.0.0.1']) + ['outcome' => 'done', 'check' => $event('false')],
        'waits for another change' => ['before' => $listen($lock('app.example.com'))] + $configure() + ['outcome' => 'retried', 'check' => fn (array $result) => expect($result['retry after'])->toBe(10)],
        'fails without the zone' => $configure(['zoneId' => 404]) + ['outcome' => 'failed', 'check' => $event('The DNS zone is no longer available.')],
        'fails for a zone of another team' => $configure(['teamId' => 2]) + ['outcome' => 'failed'],

        'deletes the record of a removed hostname' => $removed(['old.example.com', 'nothing.example.com']) + ['http' => [$one('cf-old', $remote('cf-old', 'old.example.com', '203.0.113.10', $comment('managed-old'))), $deleted], 'outcome' => 'done'],
        'keeps the record of a hostname that is used again' => $removed(['app.example.com']) + ['outcome' => 'done'],
        'forgets the record that another team uses' => $removed(['taken.example.com']) + ['outcome' => 'done'],
        'forgets a record that Coolify did not create' => $removed(['hand.example.com']) + ['outcome' => 'done'],
        'keeps the record for a service of the team' => $removed(['svc.example.com']) + ['outcome' => 'done'],
        'tries a removed hostname again' => $removed(['hand.example.com', 'old.example.com']) + ['http' => [['match' => 'GET', 'status' => 500]], 'outcome' => 'retried', 'check' => fn (array $result) => expect($result['retry after'])->toBe(60)],
        'tries again while another change runs' => ['before' => $listen($lock('old.example.com'))] + $removed(['old.example.com']) + ['outcome' => 'retried'],
        'ignores the hostnames of a deleted resource' => $removed(['old.example.com'], ['resourceId' => 999]) + ['outcome' => 'done'],
        'ignores an unknown resource type' => $removed(['old.example.com'], ['resourceType' => 'App\\Models\\Nothing']) + ['outcome' => 'done'],

        'releases the records of a deleted resource' => $gone + ['http' => [$one('cf-last', $remote('cf-last', 'last.example.com', '203.0.113.10', $comment('managed-last'))), $deleted], 'outcome' => 'done'],
        'tries the records of a deleted resource again' => $gone + ['http' => [['match' => 'GET', 'error' => 'timeout']], 'outcome' => 'retried', 'check' => fn (array $result) => expect($result['retry after'])->toBe(60)],

        'skips a check when validation is off' => ['before' => fn () => DB::table('instance_settings')->update(['is_dns_validation_enabled' => false])] + $check() + ['check' => $status('disabled')],
        'skips a check without a server' => $check(['server' => null], '') + ['check' => $status('No server')],
        'skips a check for several servers' => $check(['skipForMultipleServers' => true], '') + ['check' => $status('multi-server')],
        'accepts sslip.io' => $check(['url' => 'http://203.0.113.10.sslip.io'], '') + ['check' => $status('DNS looks correct.')],
        'fails for a URL that is not valid' => $check(['url' => 'ftp://server.test'], '') + ['check' => $status('failed')],
        'ignores the result of an older check' => $check(['checkId' => 'check-0', 'skipForMultipleServers' => true], ''),
        'ignores a removed domain' => $check(['statusKey' => 'https://c.test', 'skipForMultipleServers' => true], ''),
        'stores the result of a preview' => $check(['resource' => ['model' => 'ApplicationPreview', 'id' => 1], 'skipForMultipleServers' => true], ''),
        'stores the result of a service' => $check(['resource' => ['model' => 'ServiceApplication', 'id' => 1001], 'skipForMultipleServers' => true], ''),
        ...(DnsServer::available() ? [
            'finds the address of the server' => $check() + ['check' => $status('DNS points to 203.0.113.10 (or Cloudflare).')],
            'finds one of several addresses' => $check(['url' => 'http://round.test:8080']) + ['check' => $status('"ok"')],
            'finds an IPv6 address' => $check(['expectedIp' => '2001:db8:5:0::10']) + ['check' => $status('"ok"')],
            'names the host name of the server' => $check(also: fn () => DB::table('servers')->where('id', 1)->update(['ip' => 'ssh.example.org'])) + ['check' => $status('(ssh.example.org)')],
            'finds another address' => $check(['url' => 'https://elsewhere.test']) + ['check' => $status('Required DNS record type A')],
            'finds another IPv6 address' => $check(['url' => 'https://elsewhere.test', 'expectedIp' => '2001:db8:5::10']) + ['check' => $status('Required DNS record type AAAA')],
            'has no expected address' => $check(['expectedIp' => null]) + ['check' => $status('Check your DNS records')],
            'asks again over TCP' => $check(['url' => 'https://truncated.test']) + ['check' => $status('"ok"')],
            'asks the next server' => $check([], '127.0.0.78, '.DnsServer::ADDRESS) + ['check' => $status('"ok"')],
            'accepts a Cloudflare address without a zone' => $check(['url' => 'https://proxied.test']) + ['check' => $status('"ok"')],
            'accepts a proxied record of the server' => $check(['url' => 'https://proxied.example.com']) + ['http' => [$list($remote('cf-1', 'proxied.example.com', '203.0.113.10'))], 'check' => $status('"ok"')],
            'finds a proxied record of another server' => $check(['url' => 'https://proxied.example.com']) + ['http' => [['match' => 'name=proxied', 'body' => ['success' => true, 'result' => []]], $list($remote('cf-1', '*.example.com', '198.51.100.7'))], 'check' => $status('Cloudflare sends proxied.example.com to another server')],
        ] : []),
    ],
];
