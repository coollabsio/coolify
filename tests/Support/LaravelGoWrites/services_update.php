<?php

use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentVariable;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use Tests\Support\LaravelGoWrites\Support\Calls;

return [
    'fixtures' => function (object $f): void {
        Server::query()->where('team_id', $f->team->id)->update(['private_key_id' => PrivateKey::factory()->create(['team_id' => $f->team->id])->id]);
        $yaml = "services:\n  web:\n    image: nginx:1.27\n    volumes:\n      - type: bind\n        source: ./app.conf\n        target: /etc/app.conf\n        content: 'a=1'\n  api:\n    image: api:1\n  db:\n    image: postgres:16\n";
        $stack = function (string $name, array $attributes = []) use ($f, $yaml): Service {
            $service = Service::forceCreate($attributes + $f->location + ['uuid' => "store-$name", 'name' => $name, 'server_id' => $f->server->id, 'docker_compose_raw' => $yaml]);
            $service->parse(isNew: true);
            foreach ([...$service->applications()->get(), ...$service->databases()->get()] as $part) {
                $part->forceFill(['uuid' => "store-$name-$part->name", 'status' => 'running:healthy'])->saveQuietly();
            }

            return $service->fresh();
        };
        $f->stack = $stack('stack');
        $stack('stopped')->applications()->update(['status' => 'exited']);
        ServiceDatabase::query()->whereHas('service', fn ($query) => $query->where('uuid', 'store-stopped'))->update(['status' => 'exited']);
        $f->starred = $stack('starred');
        DB::table('stars')->insert(['starrable_type' => Service::class, 'starrable_id' => $f->starred->id, 'user_id' => $f->user->id]);
        ServiceApplication::forceCreate(['uuid' => 'store-taken', 'name' => 'taken', 'service_id' => $f->service->id, 'fqdn' => 'https://taken.example.com', 'image' => 'nginx']);
        EnvironmentVariable::create(['key' => 'MODE', 'value' => 'blue', 'resourceable_type' => Service::class, 'resourceable_id' => $f->stack->id, 'is_preview' => false]);
    },
    'run' => function (object $f, Calls $call): void {
        $call->random(['value', 'real_value']);
        $url = '/api/v1/services/store-stack';
        $web = "services:\n  web:\n    image: nginx:1.28\n    environment:\n      - MODE=\${MODE:-x}\n  api:\n    image: api:2\n  db:\n    image: postgres:16\n";

        // Access
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
            $call('PATCH', $url, ['name' => 'New name'], $status, $role);
            $call('DELETE', $url, null, $status, $role);
        }
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'member' => 403, 'foreign' => 404] as $role => $status) {
            $call('POST', "$url/stop", null, $status, $role);
        }
        foreach (['PATCH' => ['name' => 'x name'], 'DELETE' => null] as $method => $body) {
            $call($method, '/api/v1/services/other-service', $body, 404);
            $call($method, '/api/v1/services/missing', $body, 404);
        }
        $call('PATCH', $url, ['instant_deploy' => true], 403, 'write');

        // Fields
        $call('PATCH', $url, null, 400);
        $call('PATCH', $url, '{"name":', 400);
        foreach ([
            ['name' => null], ['name' => '<script>'], ['description' => 'bad `value`'], ['instant_deploy' => 'x'], ['connect_to_docker_network' => 'x'],
            ['docker_compose_raw' => null], ['docker_compose_raw' => 5], ['docker_compose_raw' => 'not base64!'], ['docker_compose_raw' => base64_encode("\xff\xfe")],
            ['docker_compose_raw' => base64_encode('services: [')], ['docker_compose_raw' => base64_encode("services:\n  web:\n    image: nginx\n    volumes:\n      - \"/a;id:/b\"\n")],
            ['urls' => 'x'], ['urls' => [['name' => 'web', 'x' => 1]]], ['urls' => [['url' => 'https://a.example.com']]], ['urls' => [['name' => 'web', 'url' => 'nonsense']]],
            ['force_domain_override' => 'x'], ['is_container_label_escape_enabled' => 'x'], ['redact_all_env_values_in_logs' => 'x'], ['include_coolify_default_variables' => 'x'],
            ['type' => 'ghost'], ['uuid' => 'store-stack', 'name' => 'x name'],
        ] as $fields) {
            $call('PATCH', $url, $fields, 422);
        }
        $call('PATCH', $url, ['docker_compose_raw' => base64_encode("services:\n  web:\n    image: nginx\n    volumes:\n      - type: bind\n        source: ./new.conf\n        target: /new.conf\n        content: secret\n")], 403, 'write');

        // Changes
        $call('PATCH', $url, ['name' => 'New name'], 200, 'write');
        $call('PATCH', $url, ['name' => 'New name'], 200);
        $call('PATCH', $url, ['name' => 'Full', 'description' => "It's here", 'connect_to_docker_network' => true, 'is_container_label_escape_enabled' => false, 'redact_all_env_values_in_logs' => true, 'include_coolify_default_variables' => false], 200, 'granted');
        $call('PATCH', $url, ['description' => null, 'connect_to_docker_network' => false, 'include_coolify_default_variables' => true, 'instant_deploy' => true]);
        $call('PATCH', $url, ['urls' => [['name' => 'web', 'url' => 'https://web.example.com:8080,http://www.web.example.com']]]);
        $call('PATCH', $url, ['urls' => [['name' => 'web', 'url' => 'https://other.example.com'], ['name' => 'missing', 'url' => 'https://b.example.com']]], 422);
        $call('PATCH', $url, ['urls' => [['name' => 'web', 'url' => 'https://again.example.com'], ['name' => 'api', 'url' => 'https://taken.example.com']]], 409);
        $call('PATCH', $url, ['force_domain_override' => true, 'urls' => [['name' => 'web', 'url' => null], ['name' => 'api', 'url' => 'https://taken.example.com']]]);
        $call('PATCH', $url, ['urls' => []]);
        $call('PATCH', $url, ['docker_compose_raw' => base64_encode(str_replace('1.28', '1.29', $web))]); // It also saves the host key.
        $call->outside(ssh: [['match' => 'docker compose', 'exit_code' => 15, 'stderr' => 'services.web is wrong']]);
        $call('PATCH', $url, ['docker_compose_raw' => base64_encode($web), 'name' => 'Not saved'], 422);
        $call->outside();
        $call('PATCH', $url, ['docker_compose_raw' => base64_encode($web)], 200, 'write');
        $call('PATCH', $url, ['docker_compose_raw' => base64_encode($web)], 200);
        $call('PATCH', $url, ['docker_compose_raw' => base64_encode("services:\n  web:\n    image: nginx:1.28\n    volumes:\n      - files:/files\n      - type: bind\n        source: ./new.conf\n        target: /new.conf\n        content: |\n          x\n  cache:\n    image: redis:7\n")]);

        // Stop
        $call('POST', "$url/stop", null, 200, 'deploy');
        $call('POST', "$url/stop", ['docker_cleanup' => false], 200);
        $call('POST', "$url/stop?docker_cleanup=0", null, 200, 'granted');
        $call('POST', '/api/v1/services/store-stopped/stop', null, 400);
        $call('POST', '/api/v1/services/missing/stop', null, 404);

        // Delete
        $call('DELETE', $url, ['delete_from_coolify_only' => true], 422);
        $call('DELETE', "$url?delete_volumes=false&docker_cleanup=0&delete_backups=1", ['delete_connected_networks' => false, 'delete_configurations' => 'no'], 200, 'granted');
        $call('DELETE', $url, null, 404);
        $call('DELETE', '/api/v1/services/store-starred');

        // A service that a coolify.json file manages
        Service::query()->where('uuid', 'store-stopped')->update(['config_key' => 'stopped']);
        EnvironmentConfigLink::withoutEvents(fn () => EnvironmentConfigLink::forceCreate(['uuid' => 'store-link', 'environment_id' => $f->environment->id, 'mode' => 'api', 'file_path' => 'coolify.json']));
        $call('PATCH', '/api/v1/services/store-stopped', ['name' => 'x name'], 403);
        $call('PATCH', '/api/v1/services/store-stopped/applications/store-stopped-web', ['description' => 'x'], 403);
        $call('PATCH', '/api/v1/services/store-stopped/databases/store-stopped-db', ['description' => 'x'], 403);
    },
];
