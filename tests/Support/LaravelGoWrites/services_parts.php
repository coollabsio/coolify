<?php

use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

return [
    'fixtures' => function (object $f): void {
        $key = PrivateKey::factory()->create(['team_id' => $f->team->id])->id;
        Server::query()->where('team_id', $f->team->id)->update(['private_key_id' => $key]);
        Fixtures::database($f, 'mysql', ['id' => 900, 'is_public' => true, 'public_port' => 13306]);
        $yaml = "services:\n  web:\n    image: nginx:1.27\n    environment:\n      - TOKEN=\${TOKEN}\n  api:\n    image: api:1\n  db:\n    image: postgres:16\n";
        $stack = function (string $name, array $location, Server $server) use ($yaml): Service {
            $service = Service::forceCreate($location + ['uuid' => "store-$name", 'name' => $name, 'server_id' => $server->id, 'docker_compose_raw' => $yaml]);
            $service->parse(isNew: true);
            foreach ([...$service->applications()->get(), ...$service->databases()->get()] as $part) {
                $part->forceFill(['uuid' => "store-$name-$part->name", 'status' => 'running:healthy'])->saveQuietly();
            }

            return $service;
        };
        $f->stack = $stack('stack', $f->location, $f->server);
        $f->stack->environment_variables()->where('key', 'TOKEN')->sole()->update(['value' => 'very-secret-token']);
        $server = function (string $name, string $ip, array $settings = [], string $user = 'root') use ($f, $key): Server {
            $server = Server::factory()->create(['uuid' => "store-$name", 'team_id' => $f->team->id, 'name' => $name, 'ip' => $ip, 'user' => $user, 'private_key_id' => $key]);
            $server->settings->update($settings + ['is_reachable' => true, 'is_usable' => true]);

            return $server;
        };
        $on = fn (Server $server, string $type = StandaloneDocker::class): array => ['environment_id' => $f->environment->id, 'destination_type' => $type, 'destination_id' => $server->standaloneDockers()->sole()->id];
        $down = $server('down', '10.0.1.1', ['is_reachable' => false]);
        $stack('ondown', $on($down), $down);
        $sudo = $server('sudo', '10.0.1.2', ['logdrain_type' => 'axiom'], 'deployer');
        $stack('onsudo', $on($sudo), $sudo);
        $swarm = $server('swarm', '10.0.1.3', ['is_swarm_manager' => true]);
        $docker = SwarmDocker::withoutEvents(fn () => SwarmDocker::forceCreate(['uuid' => 'store-swarm-docker', 'name' => 'swarm', 'network' => 'swarm', 'server_id' => $swarm->id]));
        $stack('onswarm', ['destination_type' => SwarmDocker::class, 'destination_id' => $docker->id] + $on($swarm), $swarm);
        ServiceApplication::forceCreate(['uuid' => 'store-taken', 'name' => 'taken', 'service_id' => $f->service->id, 'fqdn' => 'https://taken.example.com', 'image' => 'nginx']);
    },
    'run' => function (object $f, Calls $call): void {
        $web = '/api/v1/services/store-stack/applications/store-stack-web';
        $db = '/api/v1/services/store-stack/databases/store-stack-db';

        // Access
        foreach ([$web, $db] as $url) {
            foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
                $call('PATCH', $url, ['description' => 'x'], $status, $role);
            }
            foreach (['start', 'restart', 'stop'] as $action) {
                foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
                    $call('POST', "$url/$action", null, $status, $role);
                }
                $call('POST', "$url/$action", null, 200, 'deploy');
                $call('POST', "$url/$action?latest=1", ['force' => true], 200, 'granted');
                $call('POST', str_replace('store-stack', 'store-onsudo', $url)."/$action");
                $call('POST', str_replace('store-stack', 'store-ondown', $url)."/$action", null, 400);
                $call('POST', str_replace('store-stack', 'store-onswarm', $url)."/$action", null, 501);
                $call('POST', "$url-missing/$action", null, 404);
                $call('POST', str_replace('services/store-stack', 'services/store-onsudo', $url)."/$action", null, 404);
                $call('POST', str_replace('services/store-stack', 'services/other-service', $url)."/$action", null, 404);
            }
            $call('PATCH', "$url-missing", ['description' => 'x'], 404);
            $call('PATCH', str_replace('services/store-stack', 'services/other-service', $url), ['description' => 'x'], 404);
            $call('PATCH', $url, null, 400);
            $call('PATCH', $url, ['x' => 1, 'uuid' => 'y'], 422);
        }

        // Fields of an application
        foreach ([
            ['url' => 5], ['url' => 'nonsense'], ['url' => 'https://a.example.com,https://a.example.com'], ['url' => 'https://localhost'], ['noindex_domains' => 'x'], ['noindex_domains' => [5]],
            ['human_name' => 5], ['human_name' => str_repeat('a', 256)], ['description' => ['x']], ['image' => 5], ['exclude_from_status' => 'x'], ['is_log_drain_enabled' => 'x'],
            ['is_log_drain_enabled' => true], ['is_gzip_enabled' => null], ['traefik_certificate_resolver' => 'a b'], ['traefik_certificate_resolver' => str_repeat('a', 256)],
            ['is_stripprefix_enabled' => 'x'], ['is_force_https_enabled' => 'x'], ['is_permanent_redirect_enabled' => 'x'], ['redirect' => 'x'], ['redirect' => null], ['redirect' => 'www'],
            ['max_restart_count' => -1], ['max_restart_count' => 'x'], ['force_domain_override' => true],
        ] as $fields) {
            $call('PATCH', $web, $fields, 422);
        }
        $call('PATCH', $web, ['url' => 'https://taken.example.com'], 409);
        $call('PATCH', "$web?force_domain_override=1", ['url' => 'https://taken.example.com']);
        $call('PATCH', $web, ['url' => 'https://WEB.example.com:8080,https://www.web.example.com', 'redirect' => 'www', 'noindex_domains' => ['https://web.example.com', 'https://nope.example.com']]);
        $call('PATCH', $web, ['human_name' => 'Web', 'description' => "It's", 'image' => 'nginx:1.28', 'exclude_from_status' => true, 'is_gzip_enabled' => false, 'traefik_certificate_resolver' => 'dns', 'is_stripprefix_enabled' => 0, 'is_force_https_enabled' => '0', 'is_permanent_redirect_enabled' => true, 'max_restart_count' => 3], 200, 'write');
        $call('PATCH', $web, ['human_name' => null, 'description' => null, 'traefik_certificate_resolver' => null, 'redirect' => 'both', 'is_log_drain_enabled' => false], 200, 'granted');
        $call('PATCH', $web, ['url' => null]);
        $call('PATCH', '/api/v1/services/store-onsudo/applications/store-onsudo-web', ['is_log_drain_enabled' => true]);

        // Fields of a database
        foreach ([
            ['human_name' => 5], ['image' => null], ['is_public' => 'x'], ['public_port' => 0], ['public_port' => 70000], ['public_port_timeout' => 0], ['is_public' => true],
            ['is_log_drain_enabled' => true], ['exclude_from_status' => 'x'],
        ] as $fields) {
            $call('PATCH', $db, $fields, 422);
        }
        $call('PATCH', $db, ['is_public' => true, 'public_port' => 15432], 403, 'write');
        $call('PATCH', $db, ['is_public' => true, 'public_port' => 13306], 400);
        $call('PATCH', $db, ['human_name' => 'Main', 'description' => 'x', 'image' => 'postgres:17', 'exclude_from_status' => true, 'public_port' => 15432, 'public_port_timeout' => 60], 200, 'write');
        $call('PATCH', $db, ['is_public' => true]);
        $call('PATCH', $db, ['is_public' => 1, 'public_port' => 15433]);
        $call('PATCH', $db, ['public_port' => null], 422);
        $call('PATCH', $db, ['is_public' => false, 'public_port' => null], 200, 'granted');

        // Logs
        $logs = "\e[32mready\e[0m TOKEN=very-secret-token\npassword=hunter2hunter2\n";
        $name = fn (string $part): string => json_encode(['ID' => "id-$part", 'Names' => "$part-store-stack", 'Labels' => "a=b,coolify.name=$part-store-stack"])."\n";
        $found = [
            ['match' => 'docker logs', 'stdout' => $logs],
            ['match' => 'docker inspect', 'stdout' => '{"State":{"Status":"running"}}'],
            ['match' => 'docker ps', 'stdout' => $name('api').$name('web')],
        ];
        $service = '/api/v1/services/store-stack/logs';
        $call->outside(ssh: $found);
        foreach (["$service?sub_service_name=web", "$web/logs", "$db/logs"] as $url) {
            foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'foreign' => 404, 'scopedElsewhere' => 403] as $role => $status) {
                $call('GET', $url, null, $status, $role);
            }
            $join = str_contains($url, '?') ? '&' : '?';
            $call('GET', $url);
            $call('GET', $url.$join.'lines=5&show_timestamps=true&since=2h');
            $call('GET', $url.$join.'lines=all&until=2026-01-01T00:00:00Z');
            $call('GET', $url.$join.'lines=99999&since=1760000000&until=1h30m');
            $call('GET', $url.$join.'lines=-1');
            $call('GET', $url.$join.'lines=x&show_timestamps=x');
            $call('GET', $url.$join.'since=yesterday&until=$(id)', null, 422);
        }
        $call('POST', "$web/logs?lines=7");
        $call('GET', $service, null, 400);
        $call('GET', "$service?sub_service_name=nope", null, 404);
        $call('GET', '/api/v1/services/store-onswarm/logs?sub_service_name=web', null, 404);
        foreach (['applications/store-%s-web', 'databases/store-%s-db'] as $path) {
            foreach (['ondown' => 400, 'onswarm' => 501, 'onsudo' => 200] as $stack => $status) {
                $call('GET', "/api/v1/services/store-$stack/".sprintf($path, $stack).'/logs?until=1h', null, $status);
            }
        }
        $call->outside(ssh: [['match' => 'docker inspect', 'exit_code' => 1, 'stderr' => 'Error: No such object']]);
        $call('GET', "$web/logs", null, 400);
        $call('GET', "$db/logs", null, 400);
        $call('GET', "$service?sub_service_name=web", null, 404);
        $call->outside();
    },
];
