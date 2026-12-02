<?php

use Illuminate\Http\Request;

// The same proxy trust as App\Http\Middleware\TrustProxies ($proxies = '*').
beforeEach(fn () => Request::setTrustedProxies(['0.0.0.0/0', '::/0'], Request::HEADER_X_FORWARDED_FOR));
afterEach(fn () => Request::setTrustedProxies([], -1));

it('uses the Cloudflare client ip on cloud', function () {
    config()->set('constants.coolify.self_hosted', false);

    $request = Request::create('/', server: [
        'REMOTE_ADDR' => '10.0.0.5',
        'HTTP_CF_CONNECTING_IP' => '2001:db8::10',
    ]);

    expect(client_ip($request))->toBe('2001:db8::10');
});

it('falls back to the resolved request ip when the Cloudflare header is invalid', function () {
    config()->set('constants.coolify.self_hosted', false);

    $request = Request::create('/', server: [
        'REMOTE_ADDR' => '203.0.113.10',
        'HTTP_CF_CONNECTING_IP' => 'invalid',
    ]);

    expect(client_ip($request))->toBe('203.0.113.10');
});

it('uses the Cloudflare client ip on self-hosted instances when the request comes from Cloudflare', function (string $cloudflareEdge) {
    config()->set('constants.coolify.self_hosted', true);

    $request = Request::create('/', server: [
        'REMOTE_ADDR' => $cloudflareEdge,
        'HTTP_CF_CONNECTING_IP' => '2001:db8::20',
    ]);

    expect(client_ip($request))->toBe('2001:db8::20');
})->with(['162.158.79.140', '104.24.0.1', '2a06:98c0::1']);

it('ignores the Cloudflare header on self-hosted instances when the request does not come from Cloudflare', function () {
    config()->set('constants.coolify.self_hosted', true);

    $request = Request::create('/', server: [
        'REMOTE_ADDR' => '203.0.113.20',
        'HTTP_CF_CONNECTING_IP' => '2001:db8::20',
    ]);

    expect(client_ip($request))->toBe('203.0.113.20');
});

/**
 * A private address that is not on a network of the machine that runs the tests.
 */
function privateAddressOutsideLocalNetworks(): string
{
    foreach (['10.123.45.67', '172.31.254.9', '192.168.254.9', '100.64.12.34'] as $ip) {
        if (! ipMatch($ip, localNetworkSubnets())) {
            return $ip;
        }
    }

    throw new RuntimeException('Every candidate address is on a local network.');
}

it('ignores X-Forwarded-For from a private peer that is not on a network of the container', function () {
    config()->set('constants.coolify.self_hosted', true);
    $peer = privateAddressOutsideLocalNetworks();

    $request = Request::create('/', server: [
        'REMOTE_ADDR' => $peer,
        'HTTP_X_FORWARDED_FOR' => '203.0.113.50',
    ]);

    expect(client_ip($request))->toBe($peer);
});

it('uses X-Forwarded-For from a peer on a network of the container', function (string $peer) {
    config()->set('constants.coolify.self_hosted', true);

    $request = Request::create('/', server: [
        'REMOTE_ADDR' => $peer,
        'HTTP_X_FORWARDED_FOR' => '203.0.113.50',
    ]);

    expect(client_ip($request))->toBe('203.0.113.50');
})->with(['127.0.0.1', '::1', '::ffff:127.0.0.1']);

it('reads the subnets of the container networks', function () {
    $subnets = localNetworkSubnets([
        'eth0' => ['unicast' => [
            ['family' => 17],
            ['family' => 2, 'address' => '10.0.1.5', 'netmask' => '255.255.255.0'],
            ['family' => 10, 'address' => 'fd00:c0:1::5', 'netmask' => 'ffff:ffff:ffff:ffff::'],
            ['family' => 2, 'address' => '10.9.9.9', 'netmask' => '0.0.0.0'],
        ]],
    ]);

    expect($subnets)->toBe(['127.0.0.0/8', '::1/128', '10.0.1.5/24', 'fd00:c0:1::5/64'])
        ->and(ipMatch('10.0.1.2', $subnets))->toBeTrue()
        ->and(ipMatch('fd00:c0:1::9', $subnets))->toBeTrue()
        ->and(ipMatch('10.0.2.2', $subnets))->toBeFalse()
        ->and(ipMatch('192.168.1.50', $subnets))->toBeFalse();
});
