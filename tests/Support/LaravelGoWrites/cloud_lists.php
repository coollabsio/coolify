<?php

use App\Models\CloudProviderToken;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Calls;

return [
    'fixtures' => function (object $f): void {
        foreach ([$f, $f->other] as $side) {
            foreach (['hetzner', 'digitalocean', 'vultr', 'hostinger'] as $provider) {
                $side->{$provider} = CloudProviderToken::forceCreate(['uuid' => "$side->name-$provider", 'team_id' => $side->team->id, 'provider' => $provider, 'token' => "$side->name-secret", 'name' => $provider]);
            }
        }
        $f->tokens['memberRead'] = $f->member->createToken('memberRead', ['read'], teamId: $f->team->id)->plainTextToken;
        DB::table('cloud_provider_tokens')->insert(['uuid' => 'store-broken', 'team_id' => $f->team->id, 'provider' => 'hetzner', 'token' => 'not encrypted', 'name' => 'broken']);
    },
    'run' => function (object $f, Calls $call): void {
        $lists = [
            'hetzner' => ['locations' => 'locations', 'server-types' => 'server_types', 'images' => 'images', 'ssh-keys' => 'ssh_keys', 'firewalls' => 'firewalls', 'networks' => 'networks'],
            'digitalocean' => ['regions' => 'regions', 'sizes' => 'sizes', 'images' => 'images', 'ssh-keys' => 'ssh_keys'],
            'vultr' => ['regions' => 'regions', 'plans' => 'plans', 'os' => 'os', 'ssh-keys' => 'ssh_keys'],
            'hostinger' => ['data-centers' => null, 'catalog' => null, 'templates' => null, 'ssh-keys' => 'data', 'post-install-scripts' => 'data'],
        ];
        $items = [
            ['id' => 1, 'name' => 'fsn1/ä', 'price' => 1.50, 'empty' => (object) [], 'none' => null, 'type' => 'system', 'locations' => [
                ['name' => 'fsn1', 'available' => true, 'deprecation' => null], ['name' => 'nbg1', 'available' => false], ['name' => 'hel1', 'deprecation' => ['announced' => 'x']],
            ]],
            ['id' => 2, 'deprecated' => true, 'available' => false, 'public' => false, 'type' => 'system', 'locations' => [['name' => 'fsn1']]],
            ['id' => 'hostingercom-vps-kvm2-eur-1m', 'type' => 'snapshot', 'available' => true, 'public' => true, 'locations' => []],
            ['id' => 'hostingercom-vps-kvm2', 'type' => null, 'locations' => [['name' => 'nbg1', 'available' => true]]],
            ['id' => 'hostingercom-vps-game1', 'deprecated' => false],
        ];
        $page = fn (?string $key, array $items, mixed $next = null): array => $key === null ? $items : [$key => $items] + [
            'meta' => ['pagination' => ['next_page' => is_int($next) ? $next : null], 'links' => ['next' => is_string($next) ? $next : '']],
            'links' => ['pages' => $next === null ? (object) [] : ['next' => 'https://example.com/page']],
        ];

        foreach ($lists as $provider => $paths) {
            $token = $f->{$provider}->uuid;
            foreach ($paths as $path => $key) {
                $url = "/api/v1/$provider/$path";
                $call->outside(http: [['match' => 'GET', 'body' => $page($key, $items)]]);
                foreach (['anonymous' => 401, 'deploy' => 403, 'member' => 403, 'memberRead' => 403, 'granted' => 403, 'scoped' => 403, 'foreign' => 404] as $role => $status) {
                    $call('GET', "$url?cloud_provider_token_uuid=$token", null, $status, $role);
                }
                $call('GET', $url, null, 422);
                $call('GET', "$url?cloud_provider_token_uuid[]=x&cloud_provider_token_id[]=y&location[]=z", null, 422);
                $call('GET', "$url?cloud_provider_token_uuid=".$f->other->{$provider}->uuid, null, 404);
                $call('GET', "$url?cloud_provider_token_uuid={$f->{$provider === 'vultr' ? 'hetzner' : 'vultr'}->uuid}", null, 404);
                $call('GET', "$url?cloud_provider_token_uuid=$token", null, 200, 'read');
                $call('GET', "$url?cloud_provider_token_id=$token");
                $call('GET', $url, ['cloud_provider_token_uuid' => $token]);
            }
            $url = "/api/v1/$provider/".array_key_first($paths)."?cloud_provider_token_uuid=$token";
            $key = $paths[array_key_first($paths)];

            // Pages
            $call->outside(http: [['match' => 'GET', 'sequence' => [
                ['body' => $page($key, [$items[0]], $provider === 'vultr' ? 'https://api.vultr.com/v2/regions?cursor=bmV4dA%3D%3D&per_page=1' : 2)],
                ['body' => $page($key, [$items[1]], $provider === 'vultr' ? 'last' : null)],
            ]]]);
            $call('GET', $url);

            // Failures. Each is sent again as the service of the provider does.
            foreach ([[], ['message' => 'Bad &<b>', 'id' => 'Unauthorized', 'error' => ['message' => 'Bad', 'code' => 'unauthorized']], ['error' => 'Denied', 'message' => null], ['error' => 5], ['error' => ['message' => null]]] as $i => $body) {
                foreach ($i === 1 ? [400, 401, 403, 404, 409, 422, 423, 500, 503] : [401] as $status) {
                    $call->outside(http: [['match' => 'GET', 'status' => $status, 'body' => $body]]);
                    $call('GET', $url, null, $provider === 'hetzner' && $body !== ['error' => ['message' => null]] ? 502 : ($provider === 'hostinger' && in_array($status, [401, 403]) && $i !== 1 && $i !== 4 || $provider === 'hostinger' && $i === 1 && in_array($status, [401, 403]) ? 403 : 500));
                }
            }
            foreach (['resource_limit_exceeded', 'resource_unavailable', 'uniqueness_error', 'maintenance', 'Invalid_Input', 'no identifier'] as $code) {
                $call->outside(http: [['match' => 'GET', 'status' => 422, 'body' => ['message' => 'x', 'error' => ['message' => 'x', 'code' => $code, 'details' => ['fields' => [['name' => 'image'], ['name' => 'bad name'], ['name' => 'a[0].b']]]]]]]);
                $call('GET', $url, null, $provider === 'hetzner' ? 502 : 500);
            }
            $call->outside(http: [['match' => 'GET', 'sequence' => [['status' => 503], ['status' => 500], ['body' => $page($key, $items)]]]]);
            $call('GET', $url);
            foreach ([['RateLimit-Reset' => '1'], ['Retry-After' => '7']] as $headers) {
                $call->outside(http: [['match' => 'GET', 'status' => 429, 'headers' => $headers, 'body' => ['error' => 'slow down']]]);
                $call('GET', $url, null, $provider === 'hostinger' ? 429 : 500);
            }
            $call->outside(http: [['match' => 'GET', 'error' => 'connect']]);
            $call('GET', $url, null, 500);
            foreach (['not json', '5', 'null'] as $body) {
                $call->outside(http: [['match' => 'GET', 'body' => $body]]);
                $call('GET', $url, null, $body === '5' && $provider !== 'hetzner' ? 500 : 200);
            }
        }

        $types = "/api/v1/hetzner/server-types?cloud_provider_token_uuid={$f->hetzner->uuid}";
        $call->outside(http: [['match' => 'GET', 'body' => $page('server_types', $items)]]);
        foreach (['fsn1', '%20nbg1%20', 'hel1', 'nowhere', ''] as $location) {
            $call('GET', "$types&location=$location");
        }
        $call('GET', $types, ['location' => 'fsn1']);
        $call('GET', '/api/v1/hetzner/locations?cloud_provider_token_uuid=store-broken', null, 500);
    },
];
