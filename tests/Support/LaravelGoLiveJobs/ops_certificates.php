<?php

use App\Helpers\SslHelper;
use App\Jobs\RegenerateSslCertJob;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\SslCertificate;
use App\Models\StandaloneDocker;
use App\Models\StandaloneMongodb;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use Illuminate\Support\Facades\DB;

/*
 * New certificates for databases. PostgreSQL 1 is on server 1, and MongoDB 1 is on server 2, whose certificate ends
 * soon. The certificates 1 and 2 are the CA certificates of the servers.
 */
$team = ['team' => ['model' => 'Team', 'id' => 0]];
$certificate = fn (int $id, array $values): Closure => fn () => SslCertificate::query()->whereKey($id)->firstOrFail()->forceFill($values)->saveQuietly();
$expect = fn (int $new, int $files): Closure => function (array $result) use ($new, $files): void {
    expect($result['rows']['ssl_certificates']['added'] ?? [])->toHaveCount($new)
        ->and(substr_count(json_encode($result['queued']), 'ServerStorageSaveJob'))->toBe($files);
};
$silent = fn (array $result) => expect($result['rows'])->toBe([])->and($result['queued'])->toBe([]);

// Certificates and keys are random. A key gets a number, so a certificate still has to belong to its key.
$describe = function (array $result): array {
    $issuers = SslCertificate::query()->where('is_ca_certificate', true)->pluck('ssl_certificate')->all();
    $keys = [];
    $number = function ($key) use (&$keys): string {
        $details = openssl_pkey_get_details($key);

        return $details['ec']['curve_name'].' key '.($keys[$details['key']] ??= count($keys) + 1);
    };
    array_walk_recursive($result, function (mixed &$value) use ($issuers, $number): void {
        if (is_string($value)) {
            $value = preg_replace_callback('/-----BEGIN ([A-Z ]+)-----\n.*?\n-----END \1-----\n/s', function (array $match) use ($issuers, $number): string {
                if ($match[1] !== 'CERTIFICATE') {
                    return '<'.$number(openssl_pkey_get_private($match[0])).'>';
                }
                $fields = openssl_x509_parse($match[0]);

                return '<certificate '.json_encode([
                    $fields['subject'], $fields['issuer'], $fields['extensions']['subjectAltName'] ?? null, $fields['extensions']['extendedKeyUsage'] ?? null,
                    ($fields['validTo_time_t'] - $fields['validFrom_time_t']) / 86400, $number(openssl_pkey_get_public($match[0])),
                    array_map(fn (string $issuer): int => openssl_x509_verify($match[0], $issuer), $issuers),
                ]).'>';
            }, $value);
        }
    });

    return $result;
};
$run = fn (array $args = [], array $more = []): array => $more + ['job' => RegenerateSslCertJob::class, 'args' => $args, 'outcome' => 'done', 'normalize' => $describe];

return [
    // These jobs must change nothing.
    'idle' => [
        'keeps a certificate that ends later',
        'tells nothing without a new certificate',
        'renews nothing on an unknown server',
        'renews only the certificates of localhost for server 0',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0, 'public_ipv4' => '192.0.2.200']);
        Team::factory()->create(['id' => 0])->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root', 'ssl_certificate_renewal_webhook_notifications' => true]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        $environment = Environment::where('project_id', Project::factory()->create(['team_id' => 0])->id)->firstOrFail();
        foreach ([1 => '192.0.2.11', 2 => 'db.example.com'] as $id => $ip) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'team_id' => 0, 'ip' => $ip, 'private_key_id' => $key->id]);
        }
        $owners = [];
        foreach ([1 => StandalonePostgresql::class, 2 => StandaloneMongodb::class] as $id => $class) {
            $destination = StandaloneDocker::where('server_id', $id)->firstOrFail();
            $owners[$id] = $class::create([
                'uuid' => "database-$id", 'name' => "database-$id", 'status' => 'running:healthy', 'enable_ssl' => true, 'environment_id' => $environment->id,
                'destination_id' => $destination->id, 'destination_type' => $destination->getMorphClass(),
                ...($id === 1 ? ['postgres_password' => 'secret'] : ['mongo_initdb_root_password' => 'secret']),
            ]);
        }
        DB::statement('TRUNCATE ssl_certificates, local_file_volumes RESTART IDENTITY CASCADE');
        $ca = array_map(fn (int $id): SslCertificate => SslHelper::generateSslCertificate(commonName: 'Coolify CA Certificate', serverId: $id, isCaCertificate: true, validityDays: 3650), [1 => 1, 2 => 2]);
        foreach ($owners as $id => $owner) {
            SslHelper::generateSslCertificate(
                commonName: $owner->uuid, subjectAlternativeNames: ["DNS:{$owner->uuid}", 'DNS:old.example.com', 'IP:192.0.2.99'], resourceType: $owner->getMorphClass(), resourceId: $owner->id, serverId: $id,
                caCert: $ca[$id]->ssl_certificate, caKey: $ca[$id]->ssl_private_key, configurationDir: "/data/coolify/databases/{$owner->uuid}", mountPath: $id === 1 ? '/var/lib/postgresql/certs' : '/etc/mongo/certs', isPemKeyFileRequired: $id === 2,
            );
        }
        SslCertificate::query()->whereKey(4)->update(['valid_until' => '2026-03-18 05:06:07']);
    },

    'cases' => [
        'renews a certificate that ends in 14 days' => $run([], ['check' => $expect(1, 1)]),
        'keeps a certificate that ends later' => $run([], ['before' => $certificate(4, ['valid_until' => '2026-03-18 05:06:08']), 'check' => $silent]),
        'tells the team' => $run($team, ['check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('SslExpirationNotification')]),
        'tells the team about each database' => $run([...$team, 'force_regeneration' => true], ['check' => $expect(2, 3)]),
        'tells nothing without a new certificate' => $run([...$team, 'server_id' => 1], ['check' => $silent]),
        'renews all certificates of a server' => $run(['server_id' => 1, 'force_regeneration' => true], ['check' => $expect(1, 2)]),
        'renews the certificates of each server without a server' => $run(['force_regeneration' => true], ['check' => $expect(2, 3)]),
        // Server 0 is localhost, which has no database here.
        'renews only the certificates of localhost for server 0' => $run(['server_id' => 0, 'force_regeneration' => true], ['runtimes' => ['go'], 'check' => $silent]),
        'renews nothing on an unknown server' => $run(['server_id' => 99, 'force_regeneration' => true], ['check' => $silent]),
        'skips a server without a CA certificate' => $run(['force_regeneration' => true], ['before' => fn () => SslCertificate::query()->whereKey(1)->delete(), 'check' => $expect(1, 1)]),
        'skips a deleted server' => $run(['force_regeneration' => true], ['before' => fn () => DB::table('servers')->where('id', 1)->update(['deleted_at' => now()]), 'check' => $expect(1, 1)]),
        'skips a CA certificate that is a path' => $run([...$team, 'force_regeneration' => true], ['before' => $certificate(1, ['ssl_certificate' => 'file:///etc/hostname']), 'check' => $expect(1, 1)]),
        'keeps going after an invalid name' => $run(['force_regeneration' => true], ['before' => $certificate(3, ['subject_alternative_names' => ['DNS:a b']]), 'check' => $expect(1, 1)]),
        'keeps going after an invalid common name' => $run(['force_regeneration' => true], ['before' => $certificate(3, ['common_name' => "a\nCA:TRUE"]), 'check' => $expect(1, 1)]),
        'renews without other names' => $run(['server_id' => 1, 'force_regeneration' => true], ['before' => $certificate(3, ['subject_alternative_names' => null, 'common_name' => 'postgres'])]),
        'renews for a deleted database without files' => $run([...$team, 'force_regeneration' => true, 'server_id' => 1], ['before' => fn () => DB::table('standalone_postgresqls')->update(['deleted_at' => now()]), 'check' => $expect(1, 0)]),
        'renews without a directory' => $run([...$team, 'force_regeneration' => true, 'server_id' => 1], ['before' => $certificate(3, ['configuration_dir' => null]), 'check' => $expect(1, 0)]),
        'keeps files at other paths' => $run(['force_regeneration' => true, 'server_id' => 1], ['before' => fn () => LocalFileVolume::withoutEvents(fn () => LocalFileVolume::forceCreate(['uuid' => 'other', 'fs_path' => '/data/coolify/databases/database-1/other', 'mount_path' => '/var/lib/postgresql/certs/other', 'content' => 'x', 'resource_type' => StandalonePostgresql::class, 'resource_id' => 1]))]),
        'does not run without its team' => $run(['team' => ['model' => 'Team', 'id' => 99], 'force_regeneration' => true], ['outcome' => 'failed', 'runtimes' => ['go'], 'check' => fn (array $result) => expect($result['queued'])->toBe([])->and($result['rows'])->not->toHaveKey('ssl_certificates')]),
    ],
];
