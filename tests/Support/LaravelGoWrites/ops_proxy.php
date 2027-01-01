<?php

use App\Models\Application;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use Tests\Support\LaravelGoWrites\Support\Calls;

/** The settings, the Compose file and the restart of the proxy of a server. */
return [
    'fixtures' => function (object $f): void {
        $token = $f->user->createToken('server', ['read', 'write', 'deploy'], teamId: $f->team->id);
        $token->accessToken->update(['scopes' => [['scope' => 'server', 'uuid' => $f->server->uuid]]]);
        $f->tokens['server'] = $token->plainTextToken;
        $f->tokens['sensitive'] = $f->user->createToken('sensitive', ['read', 'read:sensitive', 'write', 'deploy'], teamId: $f->team->id)->plainTextToken;
        $f->key = PrivateKey::factory()->create(['team_id' => $f->team->id]);
        $make = function (string $name, array $proxy, array $settings = [], array $attributes = []) use ($f): Server {
            $server = Server::factory()->create($attributes + ['uuid' => "store-$name", 'team_id' => $f->team->id, 'private_key_id' => $f->key->id, 'name' => $name, 'ip' => '10.0.2.'.(Server::count() + 1)]);
            $server->settings->update($settings + ['is_reachable' => true, 'is_usable' => true]);
            foreach (['redirect_enabled' => true] + $proxy as $key => $value) {
                $server->proxy->set($key, $value);
            }
            $server->save();

            return $server;
        };
        $f->old = $make('old', ['type' => 'TRAEFIK', 'status' => 'running', 'unknown_host_status' => 503]);
        $f->old->forceFill(['detected_traefik_version' => 'v3.3.1'])->save();
        $f->new = $make('new', ['type' => 'TRAEFIK', 'status' => 'running', 'unknown_host_status' => 404]);
        $f->new->forceFill(['detected_traefik_version' => '3.6.1'])->save();
        $f->caddy = $make('caddy', ['type' => 'CADDY', 'status' => 'running', 'unknown_host_status' => 404], [], ['user' => 'deploy']);
        $f->swarm = $make('swarm', ['type' => 'TRAEFIK', 'status' => 'running'], ['is_swarm_manager' => true]);
        $f->none = $make('none', ['type' => 'NONE']);
        $f->down = $make('down', ['type' => 'TRAEFIK'], ['is_reachable' => false]);
        $f->maintained = $make('maintained', ['type' => 'TRAEFIK', 'redirect_enabled' => false]);
        $f->localhost = $make('localhost', ['type' => 'TRAEFIK'], [], ['id' => 0, 'uuid' => 'root-localhost', 'team_id' => 0, 'private_key_id' => PrivateKey::factory()->create(['team_id' => 0])->id, 'ip' => 'host.docker.internal']);
        $f->local = $make('local', ['type' => 'CADDY'], [], ['ip' => 'host.docker.internal']);
        foreach (['new' => 'shop.example.com', 'caddy' => 'https://App.example.com/blog', 'maintained' => 'https://down.example.com'] as $name => $domain) {
            $network = StandaloneDocker::where('server_id', $f->{$name}->id)->first() ?? StandaloneDocker::create(['uuid' => "store-net-$name", 'name' => $name, 'network' => "net-$name", 'server_id' => $f->{$name}->id]);
            Application::factory()->create(['uuid' => "store-app-$name", 'fqdn' => str_starts_with($domain, 'http') ? $domain : "http://$domain", 'environment_id' => $f->environment->id, 'destination_id' => $network->id, 'destination_type' => StandaloneDocker::class, 'is_maintenance_enabled' => $name === 'maintained']);
        }
        SwarmDocker::query()->firstOrCreate(['server_id' => $f->swarm->id, 'network' => 'overlay'], ['uuid' => 'store-overlay', 'name' => 'overlay']);
    },
    'run' => function (object $f, Calls $call): void {
        $all = '/api/v1/servers';
        $call->mayLog('PHP cannot convert the array', 'disk full', 'read-only file system');
        $server = "$all/{$f->server->uuid}";
        $access = function (string $method, string $path, ?array $body) use ($call, $f, $all): void {
            foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'scopedResource' => 403, 'scopedElsewhere' => 403, 'foreign' => 404] as $role => $status) {
                $call($method, "$all/{$f->server->uuid}/$path", $body, $status, $role);
            }
            $call($method, "$all/{$f->other->server->uuid}/$path", $body, 404);
            $call($method, "$all/missing/$path", $body, 404);
        };
        $services = fn (string $proxy, array $service): string => json_encode(['services' => [$proxy => $service]], JSON_UNESCAPED_SLASHES);
        $traefik = fn (mixed $ports = [], array $more = []): string => $services('traefik', ['container_name' => 'coolify-proxy', 'image' => 'traefik:v3.6', 'ports' => $ports, ...$more]);

        // The settings
        $access('PATCH', 'proxy', ['redirect_enabled' => false]);
        foreach ([[], '{"a"'] as $body) {
            $call('PATCH', "$server/proxy", $body, 400);
        }
        foreach ([
            ['x' => 1], ['redirect_enabled' => 'yes', 'generate_exact_labels' => null], ['redirect_url' => 5], ['redirect_url' => 'nope', 'unknown_host_status' => 500], ['redirect_url' => 'http://127.0.0.1/'],
            ['unknown_host_status' => 'a'], ['unknown_host_status' => null], ['proxy_error_page' => str_repeat('a', 1048577)],
            ['traefik_certificate_resolver' => 'a b'], ['traefik_certificate_resolver' => str_repeat('a', 256)], ['traefik_certificate_resolver' => 5],
            ['proxy_type' => 5], ['proxy_type' => 'haproxy'],
        ] as $body) {
            $call('PATCH', "$server/proxy", $body, 422);
        }
        $call('PATCH', "$server/proxy", ['proxy_error_page' => ['a']], 500);
        $call('PATCH', "$all/missing/proxy", ['x' => 1], 422);
        foreach ([['proxy_type' => 'caddy'], ['redirect_url' => null], ['proxy_error_page' => null], ['traefik_certificate_resolver' => 'dns']] as $body) {
            $call('PATCH', "$all/store-old/proxy", $body, 403, 'write');
        }
        $call('PATCH', "$all/store-old/proxy", ['generate_exact_labels' => true, 'traefik_certificate_resolver' => 'letsencrypt', 'proxy_type' => 'traefik'], 200, 'write');
        $call('PATCH', "$all/store-old/proxy", ['generate_exact_labels' => '0', 'proxy_type' => null], 200, 'sensitive');
        $call('PATCH', "$all/store-old/proxy", ['unknown_host_status' => 503], 200, 'write');
        $call('PATCH', "$all/store-old/proxy", ['unknown_host_status' => '404'], 200);
        $call('PATCH', "$server/proxy", ['redirect_enabled' => true], 200, 'server');
        $call('PATCH', "$all/store-new/proxy", ['proxy_error_page' => '<h1>Gone & "lost"</h1>', 'traefik_certificate_resolver' => 'dns-01'], 200);
        $call('PATCH', "$all/store-new/proxy", ['proxy_error_page' => '', 'traefik_certificate_resolver' => 'none'], 200);
        $call('PATCH', "$all/store-new/proxy", ['redirect_url' => 'https://example.com/?a=1&b=2'], 200);
        $call('PATCH', "$all/store-new/proxy", ['redirect_url' => '', 'redirect_enabled' => 0], 200);
        $call('PATCH', "$all/store-caddy/proxy", ['redirect_enabled' => '1'], 200);
        $call('PATCH', "$all/store-caddy/proxy", ['redirect_url' => 'https://example.com', 'traefik_certificate_resolver' => 'dns'], 200);
        $call('PATCH', "$all/store-caddy/proxy", ['redirect_enabled' => false], 200);
        $call('PATCH', "$all/store-swarm/proxy", ['unknown_host_status' => 404], 200);
        $call('PATCH', "$all/store-swarm/proxy", ['unknown_host_status' => 503], 200);
        $call('PATCH', "$all/store-maintained/proxy", ['redirect_url' => null], 200);
        $call('PATCH', "$all/store-none/proxy", ['redirect_url' => 'https://example.com', 'traefik_certificate_resolver' => 'a'], 200);
        $call('PATCH', "$all/store-down/proxy", ['redirect_url' => 'https://example.com', 'traefik_certificate_resolver' => 'a', 'proxy_type' => 'none'], 200);
        $call('PATCH', "$all/store-old/proxy", ['proxy_type' => 'Caddy', 'redirect_enabled' => true], 200);
        $call('PATCH', "$all/store-old/proxy", ['proxy_type' => 'NGINX'], 200, 'root');

        // The routes of the dashboard on the localhost server
        foreach ([['http://coolify.example.com', false], ['https://coolify.example.com', false], ['https://[2001:db8::1]', true], [null, false]] as $index => [$fqdn, $force]) {
            instanceSettings()->forceFill(['fqdn' => $fqdn, 'is_dashboard_force_https_enabled' => $force])->saveQuietly();
            foreach (['root-localhost' => 'instance', 'store-local' => 'root'] as $uuid => $role) {
                $call('PATCH', "$all/$uuid/proxy", ['traefik_certificate_resolver' => ['le', 'none', 'dns', 'le'][$index]], 200, $role);
            }
        }

        // A command that fails
        $call->outside(ssh: [['match' => 'error-pages/cgi-bin', 'exit_code' => 1, 'stderr' => "disk full\n"]]);
        $call('PATCH', "$all/store-new/proxy", ['redirect_enabled' => true], 500);
        $call->outside();

        // The Compose file
        $access('PUT', 'proxy/configuration', ['configuration' => $traefik()]);
        $url = "$server/proxy/configuration";
        foreach ([[], '{"a"'] as $body) {
            $call('PUT', $url, $body, 400);
        }
        $port = fn (array $more): array => $more + ['target' => 80];
        foreach ([
            ['x' => 1], ['configuration' => 5], ['configuration' => ''], ['configuration' => null], ['configuration' => $traefik(), 'x' => 1], ['configuration' => base64_encode(" \n")], ['configuration' => base64_encode("\xff\xfe\x00\x80")],
            ['configuration' => "a: b: c\n  - d"], ['configuration' => "services:\n\ttraefik: x"],
            ['configuration' => "services:\n  traefik:\n    image: traefik\n"], ['configuration' => "services:\n  caddy:\n    container_name: web\n"], ['configuration' => "services:\n  caddy: !reset\n    container_name: coolify-proxy\n"],
            ...array_map(fn (mixed $ports): array => ['configuration' => $traefik($ports)], [
                '80:80', ['a' => 1], [null], [true], [1.5], [0], [65536], ['0'], ['a'], ['80:'], [':80'], ['1:2:3:4'], ['80/icmp'], ['80:80/'], ['300.1.1.1:80:80'], ['[::1]80:80'], ['[::1]:80:'], ['[zz]:80:80'], ['20-10:80'], ['80-70000'],
                ['99999999999999999999'], ['${PORT};80'], ['$(x):80'], [[80, 443]], [['published' => 80]], [$port(['target' => '80-90'])], [$port(['target' => '${A:-80-90}'])], [$port(['target' => null])], [$port(['protocol' => 'icmp'])], [$port(['protocol' => 5])],
                [$port(['host_ip' => 'x'])], [$port(['host_ip' => null])], [$port(['published' => '90-80'])], [$port(['published' => 'a${B}!'])], [$port(['published' => null])],
            ]),
        ] as $body) {
            $call('PUT', $url, $body, 422);
        }
        $call('PUT', "$all/store-down/proxy/configuration", ['configuration' => $traefik()], 400);
        $valid = ['80:80', 443, '443:443/UDP', '127.0.0.1:8080:8080', '[::1]:81:81', '127.0.0.1::82', '7000-7010:7000-7010', '${PORT:-80}:80', '${A}:${B?x}', '$C/tcp', $port(['published' => '8443', 'protocol' => 'TCP', 'host_ip' => '10.0.0.1']), $port(['target' => '${T:-90}', 'published' => '${P}', 'host_ip' => '$IP', 'protocol' => '${PROTO:-tcp}'])];
        $call('PUT', $url, ['configuration' => $traefik($valid)], 200, 'server');
        $call('PUT', $url, ['configuration' => $traefik($valid)], 200, 'sensitive');
        $call('PUT', $url, ['configuration' => base64_encode("# Größe\n".$traefik())], 200, 'sensitive');
        $call('PUT', $url, ['configuration' => "services:\n  traefik:\n    container_name: !override coolify-proxy\n    ports: !reset []\n"], 200);
        $call('PUT', $url, ['configuration' => "services:\n  web:\n    image: x\n"], 200);
        $call('PUT', "$all/store-caddy/proxy/configuration", ['configuration' => $services('caddy', ['container_name' => 'coolify-proxy'])], 200);
        $call('PUT', "$all/store-caddy/proxy/configuration", ['configuration' => $services('caddy', ['container_name' => 'coolify-proxy', 'ports' => null])], 200);
        $call('PUT', "$all/store-swarm/proxy/configuration", ['configuration' => "services:\n  traefik:\n    image: traefik\n"], 200);
        $call('PUT', "$all/store-none/proxy/configuration", ['configuration' => 'plain text'], 200);

        // The history keeps 20 versions and the applied one, and starts with the file from before it.
        $f->old->refresh()->proxy->last_saved_proxy_configuration = $traefik([80]);
        $f->old->proxy->last_saved_settings = 'not a hash';
        $f->old->proxy->last_applied_settings = md5(base64_encode($traefik([80])));
        $f->old->saveQuietly();
        foreach (range(1, 22) as $number) {
            $call('PUT', "$all/store-old/proxy/configuration", ['configuration' => $traefik([$number])], 200);
        }
        $call->outside(ssh: [['match' => 'docker-compose.yml', 'exit_code' => 1, 'stderr' => "read-only file system\n"]]);
        $call('PUT', $url, ['configuration' => $traefik([99])], 500);
        $call->outside();
    },
];
