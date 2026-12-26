<?php

use App\Jobs\RenewTraefikCertificateJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Sleep;

/*
 * The renewal of one Traefik certificate: it leaves acme.json, the proxy restarts, and it comes back when no new
 * certificate arrives. Server 1 has a non-root user. The Go worker waits for the 5 seconds between two checks.
 */
$one = fn (string $domain, string $text = 'first'): array => ['domain' => ['main' => $domain, 'sans' => ["www.$domain"]], 'certificate' => base64_encode("$text/é"), 'key' => 'a/b+c=', 'Store' => 'default'];
$account = ['Email' => "jos\u{e9}/x@example.com", 'Registration' => ['body' => ['status' => 'valid', 'contact' => new stdClass], 'uri' => 'https://acme.example.com/1'], 'KeyType' => '4096', 'Ratio' => 1.5];
$store = fn (?array $certificates, array $more = []): string => json_encode(['letsencrypt' => ['Account' => $account, 'Certificates' => $certificates], ...$more]);
$id = fn (string $resolver, array $certificate): string => hash('sha256', "$resolver\0".json_encode($certificate, JSON_UNESCAPED_SLASHES));
$read = fn (?string ...$contents): array => ['match' => '__COOLIFY_ACME_FILE_TOO_LARGE__', 'sequence' => array_map(fn (?string $text): array => ['stdout' => $text === null ? '' : (str_starts_with($text, '__') ? $text : base64_encode($text))], $contents)];

$normalize = function (array $result): array {
    // The queue of a synchronous job writes its own failed job.
    unset($result['rows']['failed_jobs']);
    array_walk_recursive($result, function (mixed &$value): void {
        // Only Go checks that acme.json did not change after it was read.
        $value = is_string($value) ? preg_replace('~if \[ "\$\(sha256sum.*? exit 1; fi; ~', '', $value) : $value;
        $value = is_string($value) ? preg_replace(['~coolify-acme-[0-9a-f]{16}\.json~', '~\S*/coolify-acme-\w{6,}(?!\.json)~', '~(acme\.json\.coolify-)[0-9a-f]{16}~', '~(acme\.json\.backup-(?:\d{8}T\d{6}Z-)?)[0-9a-f]{8}~'], ['coolify-acme-<random>.json', '<tmp>/coolify-acme', '$1<random>', '$1<random>'], $value) : $value;
    });

    return $result;
};
$case = fn (array $ssh, array $more = [], int $server = 1, ?string $certificate = null): array => $more + [
    'job' => RenewTraefikCertificateJob::class, 'outcome' => 'done', 'ssh' => $ssh, 'normalize' => $normalize,
    'before' => fn () => Sleep::fake(), 'cache' => ["proxy-transition:server-$server"],
    'args' => ['server' => ['model' => 'Server', 'id' => $server], 'certificateId' => $certificate ?? $id('letsencrypt', $one('example.com'))],
];
$original = $store([$one('other.example.com'), $one('example.com')]);
$removed = $store([$one('other.example.com')]);
$renewed = $store([$one('other.example.com'), $one('example.com', 'second')]);
$uploads = fn (array $result): array => array_values(array_filter(array_map(fn (array $call): ?string => $call['program'] === 'scp' ? $call['file'][1] ?? null : null, $result['outside']['ssh'])));
$counts = fn (int $saves, int $restarts): Closure => fn (array $result) => expect($uploads($result))->toHaveCount($saves)
    ->and(substr_count(json_encode($result['queued']), 'CoolifyTask'))->toBe($restarts);

return [
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        Team::factory()->create(['id' => 0]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        foreach ([1 => 'deploy', 2 => 'root'] as $id => $user) {
            $server = Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'team_id' => 0, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
            foreach (['type' => 'TRAEFIK', 'status' => 'running', 'unknown_host_status' => 404, 'redirect_enabled' => true] as $name => $value) {
                $server->proxy->set($name, $value);
            }
            $server->saveQuietly();
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
    },

    'cases' => [
        'renews as a non-root user' => $case([$read($original, $renewed)], ['check' => $counts(1, 1)]),
        'waits for the file and the certificate' => $case([$read($original, null, $renewed)], ['check' => $counts(1, 1)], 2),
        'renews a certificate of another resolver' => $case([$read($store(null, ['dns' => ['Account' => null, 'Certificates' => [$one('example.com'), 'broken', ['domain' => ['main' => '']]]]]), $store([$one('example.com', 'second')]))], ['check' => $counts(1, 1)], 2, $id('dns', $one('example.com'))),
        'removes only one of two equal certificates' => $case([$read($store([$one('example.com'), $one('example.com')]), $renewed)], [], 2),
        'does nothing for an unknown certificate' => $case([$read($original)], ['check' => $counts(0, 0)], 2, str_repeat('a', 64)),
        'fails without a file' => $case([$read(null)], ['outcome' => 'failed', 'check' => $counts(0, 0)], 2),
        'fails with an invalid file' => $case([$read('{"letsencrypt":')], ['outcome' => 'failed', 'check' => $counts(0, 0)], 2),
        'fails with a large file' => $case([$read('__COOLIFY_ACME_FILE_TOO_LARGE__')], ['outcome' => 'failed', 'check' => $counts(0, 0)], 2),
        'compares the file with the one that it read' => $case([$read($original, $renewed)], ['runtimes' => ['go'], 'normalize' => null, 'check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain(hash('sha256', $original))], 2),
        'fails when it cannot save the file' => $case([$read($original), ['match' => 'umask 077', 'exit_code' => 1, 'stderr' => 'No space left on device']], ['outcome' => 'failed', 'check' => $counts(1, 0)], 2),
        'puts the certificate back after a failed restart' => $case([$read($original, $removed), ['match' => 'docker-compose.yml', 'exit_code' => 1, 'stderr' => 'read-only file system']], ['outcome' => 'failed', 'check' => fn (array $result) => expect($uploads($result)[1])->toContain('"www.example.com"')]),
        'puts the certificate back after a broken file' => $case([$read($original, '{', $store(null))], ['outcome' => 'failed', 'check' => $counts(2, 2)], 2),
        'puts the whole file back when it is gone' => $case([$read($original, '{', null)], ['outcome' => 'failed', 'check' => fn (array $result) => expect($uploads($result)[1])->toBe($original)], 2),
        'cannot put it back next to a resolver without certificates' => $case([$read($store([$one('example.com')], ['dns' => ['Certificates' => null]]), '{', $removed)], ['outcome' => 'failed', 'check' => $counts(1, 1)], 2),
        'does not run without its server' => $case([], ['outcome' => 'failed', 'runtimes' => ['go'], 'check' => $counts(0, 0)], 99),
        'renews next to a maintenance page' => $case([$read($original, $renewed)], ['check' => $counts(1, 1), 'before' => function () {
            $destination = StandaloneDocker::where('server_id', 2)->firstOrFail();
            Application::factory()->create([
                'environment_id' => Environment::where('project_id', Project::factory()->create(['team_id' => 0])->id)->firstOrFail()->id, 'fqdn' => 'https://app.example.com',
                'destination_id' => $destination->id, 'destination_type' => $destination->getMorphClass(), 'is_maintenance_enabled' => true, 'maintenance_page' => 'x',
            ]);
        }], 2),
        // Five minutes in Go.
        ...(getenv('LARAVEL_GO_SLOW') ? ['puts the certificate back without a new one' => $case([$read($original, $removed)], ['check' => $counts(2, 2)], 2)] : []),
    ],
];
