<?php

use App\Livewire\Settings\Advanced;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Once;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('constants.coolify.self_hosted', true);
    // The same proxy trust as App\Http\Middleware\TrustProxies ($proxies = '*').
    Request::setTrustedProxies(['0.0.0.0/0', '::/0'], Request::HEADER_X_FORWARDED_FOR);
    $this->settings = InstanceSettings::forceCreate(['id' => 0]);
});

afterEach(fn () => Request::setTrustedProxies([], -1));

function clientIpFrom(string $peer): string
{
    Once::flush();

    return client_ip(Request::create('/', server: [
        'REMOTE_ADDR' => $peer,
        'HTTP_X_FORWARDED_FOR' => '203.0.113.50',
    ]));
}

it('trusts only the configured proxies', function () {
    $neighbour = collect(localNetworkSubnets())
        ->map(fn (string $cidr) => explode('/', $cidr)[0])
        ->first(fn (string $ip) => ! ipMatch($ip, ['127.0.0.0/8', '::1/128']));

    $this->settings->update(['trusted_proxies' => '10.0.1.5,fd00:c0::/64']);

    expect(clientIpFrom('10.0.1.5'))->toBe('203.0.113.50')
        ->and(clientIpFrom('::ffff:10.0.1.5'))->toBe('203.0.113.50')
        ->and(clientIpFrom('fd00:c0::9'))->toBe('203.0.113.50')
        ->and(clientIpFrom('10.0.1.6'))->toBe('10.0.1.6')
        ->and(clientIpFrom('127.0.0.1'))->toBe('203.0.113.50');

    if ($neighbour !== null) {
        expect(clientIpFrom($neighbour))->toBe($neighbour);
    }
});

it('resolves container names in the trusted proxies', function () {
    Cache::put('trusted-proxy-host:coolify-proxy', ['10.0.1.7', 'fd00:c0::7'], 60);
    $this->settings->update(['trusted_proxies' => 'coolify-proxy']);

    expect(clientIpFrom('10.0.1.7'))->toBe('203.0.113.50')
        ->and(clientIpFrom('fd00:c0::7'))->toBe('203.0.113.50')
        ->and(clientIpFrom('10.0.1.8'))->toBe('10.0.1.8');
});

describe('settings form', function () {
    beforeEach(function () {
        $rootTeam = Team::find(0) ?? Team::factory()->create(['id' => 0]);
        Server::factory()->create(['id' => 0, 'team_id' => $rootTeam->id]);
        Once::flush();

        $user = User::factory()->create();
        $rootTeam->members()->attach($user->id, ['role' => 'admin']);
        $this->actingAs($user);
        session(['currentTeam' => ['id' => $rootTeam->id]]);
    });

    it('saves trusted proxies', function () {
        Livewire::test(Advanced::class)
            ->set('trusted_proxies', ' Coolify-Proxy , 172.18.0.1,fd00::/64 ')
            ->call('submit')
            ->assertDispatched('success');

        expect($this->settings->fresh()->trusted_proxies)->toBe('coolify-proxy,172.18.0.1,fd00::/64');
    });

    it('rejects invalid trusted proxies, also from a listbox save', function (string $value, string $action) {
        $this->settings->update(['trusted_proxies' => 'coolify-proxy']);

        Livewire::test(Advanced::class)
            ->set('trusted_proxies', $value)
            ->call($action)
            ->assertDispatched('error');

        expect($this->settings->fresh()->trusted_proxies)->toBe('coolify-proxy');
    })->with([
        'all IPv4' => ['0.0.0.0/0', 'submit'],
        'all IPv6' => ['::/0', 'instantSave'],
        'bad prefix' => ['10.0.0.0/33', 'submit'],
        'not a host' => ['http://proxy', 'instantSave'],
    ]);

    it('clears trusted proxies', function () {
        $this->settings->update(['trusted_proxies' => 'coolify-proxy']);

        Livewire::test(Advanced::class)
            ->set('trusted_proxies', '')
            ->call('submit')
            ->assertDispatched('success');

        expect($this->settings->fresh()->trusted_proxies)->toBeNull();
    });
});
