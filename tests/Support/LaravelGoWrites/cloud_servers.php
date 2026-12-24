<?php

use App\Models\CloudProviderToken;
use App\Models\PrivateKey;
use Tests\Support\LaravelGoWrites\Support\Calls;

return [
    'fixtures' => function (object $f): void {
        foreach ([$f, $f->other] as $side) {
            foreach (['hetzner', 'digitalocean', 'vultr', 'hostinger'] as $provider) {
                $side->{$provider} = CloudProviderToken::forceCreate(['uuid' => "$side->name-$provider", 'team_id' => $side->team->id, 'provider' => $provider, 'token' => "$side->name-secret", 'name' => $provider]);
            }
            $side->key = PrivateKey::factory()->create(['uuid' => "$side->name-key", 'team_id' => $side->team->id, 'name' => "$side->name key"]);
        }
        $f->fingerprint = PrivateKey::generateMd5Fingerprint($f->key->private_key);
        $f->public = $f->key->getPublicKey();
        $f->team->forceFill(['custom_server_limit' => 1000])->saveQuietly();
    },
    'run' => function (object $f, Calls $call): void {
        $call->random(['name'], false);
        $common = fn (string $provider): array => ['cloud_provider_token_uuid' => $f->{$provider}->uuid, 'private_key_uuid' => $f->key->uuid, 'name' => ' Web-1.Example '];
        $orders = [
            'hetzner' => $common('hetzner') + ['location' => 'fsn1', 'server_type' => 'cx22', 'image' => 15512617],
            'digitalocean' => $common('digitalocean') + ['region' => 'fra1', 'size' => 's-1vcpu-1gb', 'image' => 'ubuntu-24-04-x64'],
            'vultr' => $common('vultr') + ['region' => 'ams', 'plan' => 'vc2-1c-1gb', 'os_id' => 2284],
            'hostinger' => $common('hostinger') + ['item_id' => 'hostingercom-vps-kvm2-usd-1m', 'data_center_id' => 9, 'template_id' => 1121],
        ];
        $droplet = fn (?string $v4, ?string $v6 = null): array => ['id' => 501, 'status' => $v4 ? 'active' : 'new', 'networks' => [
            'v4' => [['type' => 'private', 'ip_address' => '10.1.0.2'], ...$v4 ? [['type' => 'public', 'ip_address' => $v4]] : []],
            'v6' => $v6 ? [['type' => 'public', 'ip_address' => $v6]] : [],
        ]];
        $instance = fn (string $v4, string $v6 = '', string $status = 'active'): array => ['id' => 'cb676a46-66fd-4dfb-b839-443f2e6c0b60', 'status' => $status, 'main_ip' => $v4, 'v6_main_ip' => $v6];
        $machine = fn (?string $ip, string $state = 'running'): array => ['id' => 17923, 'subscription_id' => 'sub-1', 'state' => $state, 'ipv4' => $ip ? [['id' => 1, 'address' => $ip]] : null, 'ipv6' => null];
        $hetzner = fn (?string $v4 = '203.0.113.5', ?string $v6 = '2001:db8:1::/64'): array => ['match' => 'POST https://api.hetzner.cloud/v1/servers', 'body' => ['server' => ['id' => 42, 'status' => 'initializing', 'public_net' => ['ipv4' => $v4 ? ['ip' => $v4] : null, 'ipv6' => $v6 ? ['ip' => $v6] : null]]]];
        $delete = ['match' => 'DELETE ', 'status' => 204];

        $keys = [
            'hetzner' => ['match' => 'GET https://api.hetzner.cloud/v1/ssh_keys', 'body' => ['ssh_keys' => [['id' => 1, 'fingerprint' => 'aa:bb'], ['id' => 7, 'fingerprint' => $f->fingerprint]]]],
            'digitalocean' => ['match' => 'GET https://api.digitalocean.com/v2/account/keys', 'body' => ['ssh_keys' => [['id' => 7, 'fingerprint' => $f->fingerprint]]]],
            'vultr' => ['match' => 'GET https://api.vultr.com/v2/ssh-keys', 'body' => ['ssh_keys' => [['id' => 'other', 'ssh_key' => 'ssh-rsa AAAA'], ['id' => 'mine', 'ssh_key' => implode(' ', array_slice(explode(' ', $f->public), 0, 2)).' me@laptop']]]],
            // Hostinger needs the list of the servers to find an order whose setup failed.
            'hostinger' => ['match' => 'GET https://developers.hostinger.com/api/vps/v1/virtual-machines', 'body' => []],
        ];
        $upload = [
            'hetzner' => [['match' => 'GET https://api.hetzner.cloud/v1/ssh_keys', 'body' => ['ssh_keys' => []]], ['match' => 'POST https://api.hetzner.cloud/v1/ssh_keys', 'status' => 201, 'body' => ['ssh_key' => ['id' => 8]]]],
            'digitalocean' => [['match' => 'GET https://api.digitalocean.com/v2/account/keys', 'body' => ['ssh_keys' => []]], ['match' => 'POST https://api.digitalocean.com/v2/account/keys', 'status' => 201, 'body' => ['ssh_key' => ['id' => 8]]]],
            'vultr' => [['match' => 'GET https://api.vultr.com/v2/ssh-keys', 'body' => ['ssh_keys' => []]], ['match' => 'POST https://api.vultr.com/v2/ssh-keys', 'status' => 201, 'body' => ['ssh_key' => ['id' => 'new']]]],
        ];
        $order = [
            'hetzner' => $hetzner(),
            'digitalocean' => ['match' => 'POST https://api.digitalocean.com/v2/droplets', 'status' => 202, 'body' => ['droplet' => $droplet('203.0.113.6')]],
            'vultr' => ['match' => 'POST https://api.vultr.com/v2/instances', 'status' => 202, 'body' => ['instance' => $instance('203.0.113.7')]],
            'hostinger' => ['match' => 'POST https://developers.hostinger.com/api/vps/v1/virtual-machines', 'body' => ['order' => ['id' => 1], 'virtual_machine' => $machine('203.0.113.8')]],
        ];
        $good = fn (string $provider): array => [$keys[$provider], $order[$provider], ['match' => 'https://developers.hostinger.com/api/vps/v1/public-keys/attach', 'body' => ['ok' => true]]];

        foreach ($orders as $provider => $body) {
            $url = "/api/v1/servers/$provider";
            $call->outside(http: $good($provider));

            // Access
            foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'foreign' => 404] as $role => $status) {
                $call('POST', $url, $body, $status, $role);
            }
            $call('POST', $url, ['cloud_provider_token_uuid' => $f->other->{$provider}->uuid] + $body, 404);
            $call('POST', $url, ['cloud_provider_token_uuid' => $f->{$provider === 'vultr' ? 'hetzner' : 'vultr'}->uuid] + $body, 404);
            $call('POST', $url, ['private_key_uuid' => $f->other->key->uuid] + $body, 404);
            $root = match ($provider) {
                'hetzner' => ['hetzner_ssh_key_ids' => [5]], 'digitalocean' => ['digitalocean_ssh_key_ids' => [5]], 'vultr' => ['vultr_ssh_key_ids' => ['five']], 'hostinger' => ['public_key_ids' => [5]],
            };
            $call('POST', $url, $body + $root, 403, 'write');
            $call('POST', $url, $body + ($provider === 'hostinger' ? ['post_install_script_id' => 3] : ['cloud_init_script' => '#!/bin/sh']), 403, 'write');
            $call('POST', $url, $body + ['instant_validate' => true], 403, 'write');

            // Validation
            $call('POST', $url, [], 400);
            $call('POST', $url, '{"a"', 400);
            $call('POST', $url, ['x' => 1], 422);
            $wrong = array_map(fn (mixed $value): mixed => is_int($value) ? 'text' : [1], $body);
            $lists = ['enable_ipv4' => 'yes', 'enable_ipv6' => 2, 'enable_backups' => [], 'monitoring' => 'on', 'disable_public_ipv4' => 'no', 'instant_validate' => 'x',
                'hetzner_ssh_key_ids' => ['a', 1.5], 'hetzner_firewall_ids' => 'a', 'hetzner_network_ids' => [[1]], 'digitalocean_ssh_key_ids' => ['x'], 'vultr_ssh_key_ids' => [5], 'public_key_ids' => ['x'], 'post_install_script_id' => 'x', 'cloud_init_script' => 'a: b: c'];
            $call('POST', $url, ['name' => 5] + $wrong + $lists, 422);
            foreach (['bad_name', '-a', str_repeat('a', 254), 'ä'] as $name) {
                $call('POST', $url, ['name' => $name] + $body, 422);
            }

            // Orders
            $call('POST', $url, $body, 201);
            $call('POST', $url, $body, 201, 'write');
            $call('POST', $url, ['name' => null, 'instant_validate' => false, 'cloud_provider_token_id' => $f->{$provider}->uuid] + array_diff_key($body, ['cloud_provider_token_uuid' => 1]), 201);
            $call('POST', $url, $body + ['instant_validate' => 'true'], 422);
            $call('POST', $url, $body + ['instant_validate' => '1'] + $root, 201);
            if (isset($upload[$provider])) {
                $call('POST', $url, $body + $root + ['cloud_init_script' => "#cloud-config\npackages: [curl]"], 201);
                $call->outside(http: [...$upload[$provider], $order[$provider]]);
                $call('POST', $url, $body, 201);
                $call->outside(http: [$upload[$provider][0], ['match' => 'POST', 'status' => 422, 'body' => ['message' => 'bad key', 'id' => 'unprocessable', 'error' => ['message' => 'exists', 'code' => 'uniqueness_error']]]]);
                $call('POST', $url, $body, in_array($provider, ['hetzner', 'digitalocean']) ? 502 : 500);
            }

            // Failures of the provider
            foreach ([400, 401, 403, 404, 409, 422, 423] as $status) {
                $call->outside(http: [$keys[$provider], ['match' => 'POST', 'status' => $status, 'body' => ['message' => 'No', 'error' => ['message' => 'No', 'code' => 'resource_unavailable', 'details' => ['fields' => [['name' => 'image']]]]]]]);
                $call('POST', $url, $body, in_array($provider, ['hetzner', 'digitalocean']) ? 502 : 500);
            }
            $call->outside(http: [$keys[$provider], ['match' => 'POST', 'status' => 409, 'body' => ['error' => 'Out of stock']]]);
            $call('POST', $url, $body, $provider === 'hostinger' ? 500 : 502);
            $call->outside(http: [$keys[$provider], ['match' => 'POST', 'status' => 429, 'headers' => ['Retry-After' => '7'], 'body' => ['message' => 'slow down']]]);
            $call('POST', $url, $body, 429);
            $call->outside(http: [$keys[$provider], ['match' => 'POST', 'status' => 201, 'body' => ['id' => 'order-1', 'strange' => true]], $delete]);
            $call('POST', $url, $body, $provider === 'hostinger' ? 202 : 500);
        }

        // Hetzner: addresses, lists and backups
        $url = '/api/v1/servers/hetzner';
        $body = $orders['hetzner'];
        $call->outside(http: [$keys['hetzner'], $hetzner(), ['match' => '/actions/enable_backup', 'status' => 201, 'body' => ['action' => []]]]);
        $call('POST', $url, $body + ['enable_ipv4' => false, 'enable_backups' => true, 'hetzner_ssh_key_ids' => [7, '9', 9], 'hetzner_firewall_ids' => [3, '3', '4'], 'hetzner_network_ids' => [6, 6]], 201);
        $call('POST', $url, $body + ['enable_ipv4' => 0, 'enable_ipv6' => false], 422);
        $call->outside(http: [$keys['hetzner'], $hetzner(), ['match' => '/actions/enable_backup', 'status' => 500]]);
        $call('POST', $url, $body + ['enable_backups' => true], 201);
        $call->outside(http: [$keys['hetzner'], $hetzner(null), $delete]);
        $call('POST', $url, $body, 201);
        $call('POST', $url, $body + ['enable_ipv6' => false], 500);

        // DigitalOcean and Vultr: the address can come later
        $call->outside(http: [$keys['digitalocean'], ['match' => 'POST', 'body' => ['droplet' => $droplet(null)]], ['match' => 'GET https://api.digitalocean.com/v2/droplets/501', 'body' => ['droplet' => $droplet('203.0.113.9', '2001:db8::9')]]]);
        $call('POST', '/api/v1/servers/digitalocean', $orders['digitalocean'] + ['enable_ipv6' => false, 'monitoring' => 0], 201);
        $call->outside(http: [$keys['digitalocean'], ['match' => 'POST', 'body' => ['droplet' => $droplet(null)]], ['match' => 'GET https://api.digitalocean.com/v2/droplets/501', 'status' => 404, 'body' => ['message' => 'gone']]]);
        $call('POST', '/api/v1/servers/digitalocean', $orders['digitalocean'], 201);
        $call->outside(http: [$keys['vultr'], ['match' => 'POST', 'body' => ['instance' => $instance('0.0.0.0', '', 'pending')]], ['match' => 'GET https://api.vultr.com/v2/instances/', 'body' => ['instance' => $instance('203.0.113.10', '2001:db8::a')]]]);
        $call('POST', '/api/v1/servers/vultr', $orders['vultr'], 201);
        $call('POST', '/api/v1/servers/vultr', $orders['vultr'] + ['disable_public_ipv4' => true], 201);
        $call('POST', '/api/v1/servers/vultr', $orders['vultr'] + ['disable_public_ipv4' => true, 'enable_ipv6' => false], 422);

        // Hostinger: the setup can fail after the payment
        $api = 'https://developers.hostinger.com/api/vps/v1/';
        $buy = ['match' => "POST {$api}virtual-machines", 'body' => ['virtual_machine' => $machine(null, 'creating')]];
        $broken = ['match' => "POST {$api}virtual-machines", 'status' => 500, 'body' => ['message' => 'Setup failed']];
        $found = fn (string $state): array => ['match' => "GET {$api}virtual-machines", 'sequence' => [['body' => [['id' => 3]]], ['body' => [['id' => 3], $machine($state === 'running' ? '203.0.113.12' : null, $state)]]]];
        $later = ['match' => "GET {$api}virtual-machines/17923", 'body' => $machine('203.0.113.11')];
        $more = ['enable_backups' => true, 'post_install_script_id' => '12', 'public_key_ids' => []];
        $call->outside(http: [$later, $keys['hostinger'], $buy]);
        $call('POST', '/api/v1/servers/hostinger', $orders['hostinger'] + $more, 201);
        $call('POST', '/api/v1/servers/hostinger', ['name' => 'plain'] + $orders['hostinger'], 201);
        $call->outside(http: [['match' => 'public-keys/attach', 'status' => 500], $keys['hostinger'], $order['hostinger']]);
        $call('POST', '/api/v1/servers/hostinger', $orders['hostinger'] + ['public_key_ids' => [4, '5']], 201);
        $call->outside(http: [['match' => 'virtual-machines/17923', 'status' => 500], $keys['hostinger'], $buy]);
        $call('POST', '/api/v1/servers/hostinger', $orders['hostinger'], 201);
        $call->outside(http: [$found('running'), $broken]);
        $call('POST', '/api/v1/servers/hostinger', $orders['hostinger'], 201);
        $call->outside(http: [$later, ['match' => '17923/setup', 'body' => $machine(null, 'creating')], $found('initial'), $broken]);
        $call('POST', '/api/v1/servers/hostinger', $orders['hostinger'], 201);
        $call->outside(http: [$later, ['match' => '17923/setup', 'status' => 422, 'body' => ['message' => 'no']], $found('initial'), $broken]);
        $call('POST', '/api/v1/servers/hostinger', $orders['hostinger'], 201);
        $call->outside(http: [$keys['hostinger'], $broken]);
        $call('POST', '/api/v1/servers/hostinger', $orders['hostinger'], 500);

        // The limit of the subscription on Coolify Cloud
        config(['constants.coolify.self_hosted' => false]);
        $f->team->forceFill(['custom_server_limit' => 1])->saveQuietly();
        foreach ($orders as $provider => $body) {
            $call('POST', "/api/v1/servers/$provider", $body, 400);
            $call('POST', "/api/v1/servers/$provider", $body, 400, 'write');
        }
        config(['constants.coolify.self_hosted' => true]);
    },
];
