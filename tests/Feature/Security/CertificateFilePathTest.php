<?php

use App\Helpers\SslHelper;
use App\Livewire\Server\CaCertificate\Show;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Models\SslCertificate;
use App\Models\Team;
use App\Models\User;
use App\Services\TraefikAcmeService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

/**
 * PHP's OpenSSL functions read a certificate or key that starts with `file://` from the disk of
 * Coolify. Certificates and keys from users, servers, or bundles must never be read that way.
 */
uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    config(['constants.ssh.mux_enabled' => false]);
    Queue::fake();

    $this->user = User::factory()->create();
    $this->team = Team::factory()->create();
    $this->user->teams()->attach($this->team, ['role' => 'owner']);
    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
    $this->server = Server::factory()->create(['team_id' => $this->team->id]);

    $key = openssl_pkey_new(['private_key_type' => OPENSSL_KEYTYPE_EC, 'curve_name' => 'prime256v1']);
    $certificate = openssl_csr_sign(openssl_csr_new(['commonName' => 'Coolify host'], $key), null, $key, 30);
    openssl_x509_export($certificate, $this->localCertificatePem);
    openssl_pkey_export($key, $this->localKeyPem);
    $this->localCertificateFile = tempnam(sys_get_temp_dir(), 'coolify-cert-');
    $this->localKeyFile = tempnam(sys_get_temp_dir(), 'coolify-key-');
    file_put_contents($this->localCertificateFile, $this->localCertificatePem);
    file_put_contents($this->localKeyFile, $this->localKeyPem);
});

afterEach(function () {
    @unlink($this->localCertificateFile);
    @unlink($this->localKeyFile);
});

test('the CA certificate page does not read a certificate file of Coolify', function () {
    $stored = SslCertificate::create([
        'server_id' => $this->server->id,
        'is_ca_certificate' => true,
        'ssl_certificate' => 'stored-certificate',
        'ssl_private_key' => 'stored-key',
        'common_name' => 'Coolify CA Certificate',
        'valid_until' => now()->addYears(10),
    ]);
    $path = 'file://'.$this->localCertificateFile;

    Livewire::test(Show::class, ['server_uuid' => $this->server->uuid])
        ->set('certificateContent', $path)
        ->call('saveCaCertificate')
        ->assertNotDispatched('success')
        ->assertSet('certificateContent', $path);

    expect($stored->fresh()->ssl_certificate)->toBe('stored-certificate');
});

test('a database certificate is not signed with a CA certificate or key file of Coolify', function (bool $certificateIsPath, bool $keyIsPath) {
    $generate = fn () => SslHelper::generateSslCertificate(
        commonName: 'db',
        resourceType: 'test',
        resourceId: 1,
        serverId: $this->server->id,
        caCert: $certificateIsPath ? 'file://'.$this->localCertificateFile : $this->localCertificatePem,
        caKey: $keyIsPath ? 'file://'.$this->localKeyFile : $this->localKeyPem,
    );

    expect($generate)->toThrow(RuntimeException::class);
    expect(SslCertificate::query()->count())->toBe(0);
})->with([
    'certificate path' => [true, false],
    'key path' => [false, true],
    'both paths' => [true, true],
]);

test('the proxy certificates page does not read a certificate file of Coolify from acme.json', function () {
    $acme = json_encode(['letsencrypt' => ['Certificates' => [[
        'domain' => ['main' => 'example.com'],
        'certificate' => base64_encode('file://'.$this->localCertificateFile),
        'key' => base64_encode('key'),
    ]]]], JSON_THROW_ON_ERROR);

    $certificates = app(TraefikAcmeService::class)->certificates($acme);

    expect($certificates[0]['expires_at'])->toBeNull();
});
