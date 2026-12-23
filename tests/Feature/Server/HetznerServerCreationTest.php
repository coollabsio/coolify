<?php

use App\Jobs\ValidateNewCloudServerJob;
use App\Livewire\Server\New\ByHetzner;
use App\Models\CloudProviderToken;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Http;
use Livewire\Livewire;

// Note: Full Livewire integration tests require database setup
// These tests verify the SSH key merging logic and public_net configuration

it('validates public_net configuration with IPv4 and IPv6 enabled', function () {
    $enableIpv4 = true;
    $enableIpv6 = true;

    $publicNet = [
        'enable_ipv4' => $enableIpv4,
        'enable_ipv6' => $enableIpv6,
    ];

    expect($publicNet)->toBe([
        'enable_ipv4' => true,
        'enable_ipv6' => true,
    ]);
});

it('validates public_net configuration with IPv4 only', function () {
    $enableIpv4 = true;
    $enableIpv6 = false;

    $publicNet = [
        'enable_ipv4' => $enableIpv4,
        'enable_ipv6' => $enableIpv6,
    ];

    expect($publicNet)->toBe([
        'enable_ipv4' => true,
        'enable_ipv6' => false,
    ]);
});

it('validates public_net configuration with IPv6 only', function () {
    $enableIpv4 = false;
    $enableIpv6 = true;

    $publicNet = [
        'enable_ipv4' => $enableIpv4,
        'enable_ipv6' => $enableIpv6,
    ];

    expect($publicNet)->toBe([
        'enable_ipv4' => false,
        'enable_ipv6' => true,
    ]);
});

it('validates IP address selection prefers IPv4 when both are enabled', function () {
    $enableIpv4 = true;
    $enableIpv6 = true;

    $hetznerServer = [
        'public_net' => [
            'ipv4' => ['ip' => '1.2.3.4'],
            'ipv6' => ['ip' => '2001:db8::1'],
        ],
    ];

    $ipAddress = null;
    if ($enableIpv4 && isset($hetznerServer['public_net']['ipv4']['ip'])) {
        $ipAddress = $hetznerServer['public_net']['ipv4']['ip'];
    } elseif ($enableIpv6 && isset($hetznerServer['public_net']['ipv6']['ip'])) {
        $ipAddress = $hetznerServer['public_net']['ipv6']['ip'];
    }

    expect($ipAddress)->toBe('1.2.3.4');
});

it('validates IP address selection uses IPv6 when only IPv6 is enabled', function () {
    $enableIpv4 = false;
    $enableIpv6 = true;

    $hetznerServer = [
        'public_net' => [
            'ipv4' => ['ip' => '1.2.3.4'],
            'ipv6' => ['ip' => '2001:db8::1'],
        ],
    ];

    $ipAddress = null;
    if ($enableIpv4 && isset($hetznerServer['public_net']['ipv4']['ip'])) {
        $ipAddress = $hetznerServer['public_net']['ipv4']['ip'];
    } elseif ($enableIpv6 && isset($hetznerServer['public_net']['ipv6']['ip'])) {
        $ipAddress = $hetznerServer['public_net']['ipv6']['ip'];
    }

    expect($ipAddress)->toBe('2001:db8::1');
});

it('validates SSH key array merging logic with Coolify key', function () {
    $coolifyKeyId = 123;
    $selectedHetznerKeys = [];

    $sshKeys = array_merge(
        [$coolifyKeyId],
        $selectedHetznerKeys
    );
    $sshKeys = array_unique($sshKeys);
    $sshKeys = array_values($sshKeys);

    expect($sshKeys)->toBe([123])
        ->and(count($sshKeys))->toBe(1);
});

it('validates SSH key array merging with additional Hetzner keys', function () {
    $coolifyKeyId = 123;
    $selectedHetznerKeys = [456, 789];

    $sshKeys = array_merge(
        [$coolifyKeyId],
        $selectedHetznerKeys
    );
    $sshKeys = array_unique($sshKeys);
    $sshKeys = array_values($sshKeys);

    expect($sshKeys)->toBe([123, 456, 789])
        ->and(count($sshKeys))->toBe(3);
});

it('validates deduplication when Coolify key is also in selected keys', function () {
    $coolifyKeyId = 123;
    $selectedHetznerKeys = [123, 456, 789];

    $sshKeys = array_merge(
        [$coolifyKeyId],
        $selectedHetznerKeys
    );
    $sshKeys = array_unique($sshKeys);
    $sshKeys = array_values($sshKeys);

    expect($sshKeys)->toBe([123, 456, 789])
        ->and(count($sshKeys))->toBe(3);
});

describe('Boarding Flow Integration', function () {
    uses(RefreshDatabase::class);

    beforeEach(function () {
        InstanceSettings::forceCreate(['id' => 0]);
        // Create a team with owner that has boarding enabled
        $this->team = Team::factory()->create([
            'show_boarding' => true,
        ]);
        $this->user = User::factory()->create();
        $this->team->members()->attach($this->user->id, ['role' => 'owner']);

        // Set current team and act as user
        $this->actingAs($this->user);
        session(['currentTeam' => $this->team]);
    });

    test('a Hetzner server that a team in onboarding creates ends the onboarding', function () {
        Bus::fake([ValidateNewCloudServerJob::class]);
        Http::fake([
            'https://api.hetzner.cloud/v1/ssh_keys' => Http::response(['ssh_key' => ['id' => 123]], 201),
            'https://api.hetzner.cloud/v1/ssh_keys*' => Http::response([
                'ssh_keys' => [],
                'meta' => ['pagination' => ['next_page' => null]],
            ], 200),
            'https://api.hetzner.cloud/v1/servers' => Http::response([
                'server' => ['id' => 456, 'public_net' => ['ipv4' => ['ip' => '203.0.113.10']]],
            ], 201),
        ]);
        $token = CloudProviderToken::factory()->create(['team_id' => $this->team->id, 'provider' => 'hetzner']);

        Livewire::test(ByHetzner::class, ['selectedTokenUuid' => $token->uuid])
            ->set('server_name', 'test-server')
            ->set('selected_location', 'nbg1')
            ->set('selected_server_type', 'cx11')
            ->set('selected_image', 15512617)
            ->set('private_key_id', PrivateKey::factory()->create(['team_id' => $this->team->id])->id)
            ->call('submit')
            ->assertRedirect(route('server.show', [Server::query()->where('hetzner_server_id', 456)->sole()->uuid]));

        expect($this->team->fresh()->show_boarding)->toBeFalse();
    });

    test('a Hetzner server that Hetzner does not create keeps the team in onboarding', function () {
        Http::fake([
            'https://api.hetzner.cloud/v1/ssh_keys' => Http::response(['ssh_key' => ['id' => 123]], 201),
            'https://api.hetzner.cloud/v1/ssh_keys*' => Http::response([
                'ssh_keys' => [],
                'meta' => ['pagination' => ['next_page' => null]],
            ], 200),
            'https://api.hetzner.cloud/v1/servers' => Http::response(['error' => ['code' => 'server_error', 'message' => 'Hetzner is down']], 500),
        ]);
        $token = CloudProviderToken::factory()->create(['team_id' => $this->team->id, 'provider' => 'hetzner']);

        Livewire::test(ByHetzner::class, ['selectedTokenUuid' => $token->uuid])
            ->set('server_name', 'test-server')
            ->set('selected_location', 'nbg1')
            ->set('selected_server_type', 'cx11')
            ->set('selected_image', 15512617)
            ->set('private_key_id', PrivateKey::factory()->create(['team_id' => $this->team->id])->id)
            ->call('submit');

        expect(Server::query()->where('team_id', $this->team->id)->exists())->toBeFalse()
            ->and($this->team->fresh()->show_boarding)->toBeTrue();
    });

    test('lists account SSH keys and firewalls as listbox options', function () {
        Livewire::test(ByHetzner::class)
            ->set('current_step', 2)
            ->set('hetznerSshKeys', [['id' => 11, 'name' => 'deploy-key']])
            ->set('hetznerFirewalls', [['id' => 38, 'name' => 'web-firewall'], ['id' => 39, 'name' => 'db-firewall']])
            ->set('selectedHetznerFirewallIds', [38])
            ->assertSee('deploy-key')
            ->assertSee('db-firewall');
    });
});

describe('Hetzner data loading', function () {
    uses(RefreshDatabase::class);

    beforeEach(function () {
        InstanceSettings::forceCreate(['id' => 0]);
        $this->team = Team::factory()->create();
        $this->user = User::factory()->create();
        $this->team->members()->attach($this->user->id, ['role' => 'owner']);

        $this->actingAs($this->user);
        session(['currentTeam' => $this->team]);

        $this->hetznerToken = CloudProviderToken::factory()->create([
            'team_id' => $this->team->id,
            'provider' => 'hetzner',
            'token' => 'test-hetzner-api-token',
        ]);

        $this->privateKey = PrivateKey::factory()->create([
            'team_id' => $this->team->id,
        ]);
    });

    test('loads firewalls and networks for the selected Hetzner token', function () {
        Http::fake([
            'https://api.hetzner.cloud/v1/locations*' => Http::response([
                'locations' => [
                    ['id' => 1, 'name' => 'nbg1', 'city' => 'Nuremberg', 'country' => 'DE', 'network_zone' => 'eu-central'],
                ],
                'meta' => ['pagination' => ['next_page' => null]],
            ], 200),
            'https://api.hetzner.cloud/v1/server_types*' => Http::response([
                'server_types' => [
                    ['id' => 1, 'name' => 'cx11', 'description' => 'CX11', 'cores' => 1, 'memory' => 2.0, 'disk' => 20, 'locations' => [['name' => 'nbg1']], 'architecture' => 'x86'],
                ],
                'meta' => ['pagination' => ['next_page' => null]],
            ], 200),
            'https://api.hetzner.cloud/v1/images*' => Http::response([
                'images' => [
                    ['id' => 15512617, 'name' => 'ubuntu-24.04', 'type' => 'system', 'deprecated' => false, 'architecture' => 'x86'],
                ],
                'meta' => ['pagination' => ['next_page' => null]],
            ], 200),
            'https://api.hetzner.cloud/v1/ssh_keys*' => Http::response([
                'ssh_keys' => [],
                'meta' => ['pagination' => ['next_page' => null]],
            ], 200),
            'https://api.hetzner.cloud/v1/firewalls*' => Http::response([
                'firewalls' => [
                    ['id' => 38, 'name' => 'web-firewall', 'rules' => []],
                ],
                'meta' => ['pagination' => ['next_page' => null]],
            ], 200),
            'https://api.hetzner.cloud/v1/networks*' => Http::response([
                'networks' => [
                    [
                        'id' => 456,
                        'name' => 'private-eu',
                        'ip_range' => '10.0.0.0/16',
                        'subnets' => [
                            ['type' => 'cloud', 'network_zone' => 'eu-central'],
                        ],
                    ],
                ],
                'meta' => ['pagination' => ['next_page' => null]],
            ], 200),
        ]);

        $component = Livewire::test(ByHetzner::class, ['selectedTokenUuid' => $this->hetznerToken->uuid])
            ->assertSet('current_step', 2)
            ->call('loadHetznerData');

        expect($component->get('hetznerFirewalls'))->toHaveCount(1)
            ->and($component->get('hetznerNetworks'))->toHaveCount(1);
    });

    test('deletes the Hetzner server when saving it in Coolify fails', function () {
        Http::fake([
            'https://api.hetzner.cloud/v1/ssh_keys' => Http::response(['ssh_key' => ['id' => 123]], 201),
            'https://api.hetzner.cloud/v1/ssh_keys*' => Http::response([
                'ssh_keys' => [],
                'meta' => ['pagination' => ['next_page' => null]],
            ], 200),
            'https://api.hetzner.cloud/v1/servers' => Http::response([
                'server' => ['id' => 456, 'public_net' => ['ipv4' => ['ip' => '203.0.113.10']]],
            ], 201),
            'https://api.hetzner.cloud/v1/servers/456' => Http::response([], 200),
        ]);

        $eventDispatcher = Server::getEventDispatcher();
        Server::setEventDispatcher(clone $eventDispatcher);
        Server::created(function (): void {
            throw new RuntimeException('local persistence failed');
        });

        try {
            Livewire::test(ByHetzner::class)
                ->set('current_step', 2)
                ->set('selected_token_id', $this->hetznerToken->id)
                ->set('server_name', 'test-server')
                ->set('selected_location', 'nbg1')
                ->set('selected_server_type', 'cx11')
                ->set('selected_image', 15512617)
                ->set('private_key_id', $this->privateKey->id)
                ->call('submit');
        } finally {
            Server::setEventDispatcher($eventDispatcher);
        }

        $this->assertDatabaseMissing('servers', ['hetzner_server_id' => 456]);
        Http::assertSent(fn ($request) => $request->method() === 'DELETE'
            && $request->url() === 'https://api.hetzner.cloud/v1/servers/456');
    });

    test('rejects submitting without a public IP protocol before calling Hetzner', function () {
        Http::fake();

        Livewire::test(ByHetzner::class)
            ->set('current_step', 2)
            ->set('selected_token_id', $this->hetznerToken->id)
            ->set('server_name', 'test-server')
            ->set('selected_location', 'nbg1')
            ->set('selected_server_type', 'cx11')
            ->set('selected_image', 15512617)
            ->set('private_key_id', $this->privateKey->id)
            ->set('enable_ipv4', false)
            ->set('enable_ipv6', false)
            ->call('submit')
            ->assertHasErrors(['enable_ipv4', 'enable_ipv6']);

        Http::assertNothingSent();
    });
    test('lists server types that are out of stock in the selected location as out of stock', function () {
        Http::fake([
            'https://api.hetzner.cloud/v1/server_types*' => Http::response([
                'server_types' => [
                    ['id' => 1, 'name' => 'cx22', 'locations' => [
                        ['id' => 1, 'name' => 'nbg1', 'available' => false, 'deprecation' => null],
                        ['id' => 2, 'name' => 'fsn1', 'available' => true, 'deprecation' => null],
                    ]],
                    ['id' => 2, 'name' => 'cx32', 'locations' => [
                        ['id' => 1, 'name' => 'nbg1', 'available' => true, 'deprecation' => null],
                    ]],
                    ['id' => 3, 'name' => 'cx11', 'locations' => [
                        ['id' => 1, 'name' => 'nbg1', 'available' => true, 'deprecation' => ['announced' => '2025-09-24T00:00:00+00:00', 'unavailable_after' => '2025-12-31T00:00:00+00:00']],
                    ]],
                ],
                'meta' => ['pagination' => ['next_page' => null]],
            ], 200),
            'https://api.hetzner.cloud/v1/*' => Http::response(['locations' => [], 'images' => [], 'ssh_keys' => [], 'firewalls' => [], 'networks' => [], 'meta' => ['pagination' => ['next_page' => null]]], 200),
        ]);

        $component = Livewire::test(ByHetzner::class, ['selectedTokenUuid' => $this->hetznerToken->uuid])
            ->call('loadHetznerData')
            ->set('selected_location', 'nbg1');

        expect(collect($component->instance()->availableServerTypes)->mapWithKeys(fn ($type) => [$type['name'] => $type['out_of_stock']])->all())
            ->toBe(['cx32' => false, 'cx22' => true]);
    });

    test('does not create a server with a server type that is out of stock in the selected location', function () {
        Http::fake([
            'https://api.hetzner.cloud/v1/server_types*' => Http::response([
                'server_types' => [
                    ['id' => 1, 'name' => 'cx22', 'locations' => [
                        ['id' => 1, 'name' => 'nbg1', 'available' => false, 'deprecation' => null],
                    ]],
                ],
                'meta' => ['pagination' => ['next_page' => null]],
            ], 200),
            'https://api.hetzner.cloud/v1/*' => Http::response(['locations' => [], 'images' => [], 'ssh_keys' => [], 'firewalls' => [], 'networks' => [], 'meta' => ['pagination' => ['next_page' => null]]], 200),
        ]);

        Livewire::test(ByHetzner::class, ['selectedTokenUuid' => $this->hetznerToken->uuid])
            ->call('loadHetznerData')
            ->set('server_name', 'test-server')
            ->set('selected_location', 'nbg1')
            ->set('selected_server_type', 'cx22')
            ->set('selected_image', 15512617)
            ->set('private_key_id', $this->privateKey->id)
            ->call('submit')
            ->assertHasErrors(['selected_server_type']);

        Http::assertNotSent(fn ($request) => $request->method() === 'POST');
    });
});
