<?php

use App\Models\DnsProviderZone;
use App\Models\IntegrationToken;
use App\Services\Dns\Providers\DigitalOceanDnsApi;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\Http;

uses(RefreshDatabase::class);

function digitalOceanOwnershipZone(string $name = 'example.com'): DnsProviderZone
{
    $token = IntegrationToken::factory()->create(['provider' => 'digitalocean', 'token' => 'secret', 'capabilities' => ['dns']]);

    return DnsProviderZone::factory()->for($token)->create(['name' => $name, 'provider_zone_id' => 'zone']);
}

function fakeDigitalOceanRecordCreation(): void
{
    Http::fake([
        'api.digitalocean.com/v2/domains/zone/records?*' => Http::response(['domain_records' => []]),
        'api.digitalocean.com/v2/domains/zone/records' => Http::sequence()
            ->push(['domain_record' => ['id' => 101]], 201)
            ->push(['domain_record' => ['id' => 102]], 201),
        'api.digitalocean.com/v2/domains/zone/records/101' => Http::response(null, 204),
    ]);
}

/** A hostname of the given length below example.com, with labels of 50 bytes or less. */
function longHostname(int $length): string
{
    return substr(str_repeat(str_repeat('b', 50).'.', 5), 0, $length - strlen('.example.com')).'.example.com';
}

test('digitalocean names the ownership TXT record after the type and the hostname', function (string $hostname, string $type, string $txtName) {
    fakeDigitalOceanRecordCreation();

    expect((new DigitalOceanDnsApi)->createRecord(digitalOceanOwnershipZone(), $type, $hostname, '203.0.113.10', false, 'coolify:abc'))->toBe('101');

    Http::assertSent(fn (Request $request) => $request->method() === 'GET' && ($request->data()['name'] ?? null) === $txtName.'.example.com' && ($request->data()['type'] ?? null) === 'TXT');
    Http::assertSent(fn (Request $request) => $request->method() === 'POST' && $request->data() === [
        'type' => 'TXT', 'name' => $txtName, 'data' => 'coolify:abc id=101', 'ttl' => 300,
    ]);
    Http::assertNotSent(fn (Request $request) => $request->method() === 'DELETE');
})->with([
    'subdomain' => ['app.example.com', 'A', '_coolify-a-app'],
    'nested subdomain' => ['api.eu.example.com', 'AAAA', '_coolify-aaaa-api.eu'],
    'zone apex' => ['example.com', 'A', '_coolify-a'],
    'upper case and final dot' => ['App.Example.COM.', 'CNAME', '_coolify-cname-app'],
    'first label of 63 bytes with the prefix' => [str_repeat('a', 52).'.example.com', 'A', '_coolify-a-'.str_repeat('a', 52)],
    'first label of 64 bytes with the prefix' => [str_repeat('a', 53).'.example.com', 'A', '_coolify-a-'.substr(hash('sha256', str_repeat('a', 53).'.example.com'), 0, 32)],
    'name of 253 bytes with the prefix' => [longHostname(242), 'A', '_coolify-a-'.substr(longHostname(242), 0, -strlen('.example.com'))],
    'name of 254 bytes with the prefix' => [longHostname(243), 'A', '_coolify-a-'.substr(hash('sha256', longHostname(243)), 0, 32)],
]);

test('digitalocean deletes the new record when the zone name is too long for the ownership TXT record', function () {
    fakeDigitalOceanRecordCreation();
    $zoneName = implode('.', array_fill(0, 4, str_repeat('c', 60))).'.com';

    expect(fn () => (new DigitalOceanDnsApi)->createRecord(digitalOceanOwnershipZone($zoneName), 'A', $zoneName, '203.0.113.10', false, 'coolify:abc'))
        ->toThrow(RuntimeException::class, 'is too long for the ownership TXT record');

    Http::assertSent(fn (Request $request) => $request->method() === 'DELETE' && str_ends_with($request->url(), '/records/101'));
    Http::assertNotSent(fn (Request $request) => $request->method() === 'POST' && ($request->data()['type'] ?? null) === 'TXT');
});
