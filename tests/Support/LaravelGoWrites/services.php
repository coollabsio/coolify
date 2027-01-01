<?php

use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\ServiceApplication;
use App\Models\SwarmDocker;
use Illuminate\Support\Facades\Cache;
use Tests\Support\LaravelGoWrites\Support\Calls;

return [
    'fixtures' => function (object $f): void {
        $server = function (string $name, array $settings = []) use ($f): Server {
            $server = Server::factory()->create(['uuid' => "store-$name", 'team_id' => $f->team->id, 'name' => $name, 'ip' => '10.0.1.'.strlen($name)]);
            $server->settings->update($settings + ['is_reachable' => true, 'is_usable' => true]);

            return $server;
        };
        $server('builder', ['server_role' => 'build']);
        $server('empty')->standaloneDockers()->delete();
        $double = $server('double');
        $double->standaloneDockers()->sole()->forceFill(['uuid' => 'store-double-first'])->save();
        SwarmDocker::withoutEvents(fn () => SwarmDocker::forceCreate(['uuid' => 'store-double-swarm', 'name' => 'swarm', 'network' => 'swarm', 'server_id' => $double->id]));
        $server('sudo')->forceFill(['user' => 'deployer'])->save();
        $server('down', ['is_reachable' => false]);
        Server::query()->where('team_id', $f->team->id)->update(['private_key_id' => PrivateKey::factory()->create(['team_id' => $f->team->id])->id]);
        ServiceApplication::forceCreate(['uuid' => 'store-taken', 'name' => 'taken', 'service_id' => $f->service->id, 'fqdn' => 'https://taken.example.com', 'image' => 'nginx']);
        $f->application->forceFill(['fqdn' => 'https://app.example.com:3000'])->save();
    },
    'run' => function (object $f, Calls $call): void {
        $call->random(['name'], sameLength: false);
        $call->random(['value', 'real_value']);
        $url = '/api/v1/services';
        $place = ['project_uuid' => 'store-project', 'environment_name' => $f->environment->name, 'server_uuid' => 'store-server'];
        $template = ['type' => 'uptime-kuma'] + $place;
        $custom = fn (string $yaml, array $more = []): array => $more + ['name' => 'Stack', 'docker_compose_raw' => base64_encode($yaml)] + $place;
        $web = "services:\n  web:\n    image: nginx:1.27\n    environment:\n      - SERVICE_FQDN_WEB_80\n      - MODE=\${MODE:-production}\n    volumes:\n      - data:/data\n  worker:\n    image: alpine\n  db:\n    image: postgres:16\n    volumes:\n      - db:/var/lib/postgresql/data\n";

        // Access
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404, 'scopedResource' => 403] as $role => $status) {
            $call('POST', $url, $template, $status, $role);
        }
        $call('POST', $url, ['instant_deploy' => true] + $template, 403, 'write');
        $call('POST', $url, '{"type": "x"', 400);
        $call('POST', $url, null, 400);
        $call('POST', $url, ['tags' => ['brand new']] + $template, 403, 'granted');

        // Location
        foreach ([
            [['project_uuid' => 'other-project'] + $template, 404],
            [array_diff_key($template, ['environment_name' => 1]), 422],
            [['environment_name' => 'missing'] + $template, 404],
            [['environment_name' => null, 'environment_uuid' => 'other-environment'] + $template, 404],
            [['server_uuid' => 'other-server'] + $template, 404],
            [['server_uuid' => 'store-builder'] + $template, 422],
            [['server_uuid' => 'store-empty'] + $template, 400],
            [['server_uuid' => 'store-double'] + $template, 400],
            [['server_uuid' => 'store-double', 'destination_uuid' => 'store-destination'] + $template, 422],
        ] as [$body, $status]) {
            $call('POST', $url, $body, $status);
        }

        // Fields
        foreach ([
            ['project_uuid' => null], ['server_uuid' => 5], ['environment_uuid' => 5], ['destination_uuid' => 5], ['type' => null], ['type' => 5],
            ['name' => null], ['name' => '<script>'], ['description' => 'bad `value`'], ['instant_deploy' => 'x'], ['connect_to_docker_network' => 'x'],
            ['urls' => 'x'], ['urls' => ['x']], ['urls' => [['name' => 'x', 'url' => 'https://a.example.com', 'y' => 1]]], ['urls' => [['url' => 'https://a.example.com']]],
            ['urls' => [['name' => 'uptime-kuma', 'url' => 'nonsense']]], ['urls' => [['name' => 'uptime-kuma', 'url' => 5]]],
            ['force_domain_override' => 'x'], ['is_container_label_escape_enabled' => 'x'], ['redact_all_env_values_in_logs' => 'x'],
            ['tags' => 'x'], ['tags' => ['a']], ['tags' => ['<b>a</b>']], ['x' => 1], ['docker_compose_raw' => base64_encode($web)],
        ] as $fields) {
            $call('POST', $url, $fields + $template, 422);
        }
        $call('POST', $url, $place, 422);
        $call('POST', $url, ['type' => 'no-such-service'] + $place, 404);

        // Templates
        $call('POST', $url, $template, 201);
        $call('POST', $url, ['name' => 'My monitor', 'description' => "It's here", 'instant_deploy' => true, 'connect_to_docker_network' => true, 'is_container_label_escape_enabled' => false, 'redact_all_env_values_in_logs' => true, 'tags' => ['New Tag', 'store-tag'], 'urls' => [['name' => 'uptime-kuma', 'url' => 'https://status.example.com:3001,https://WWW.status.example.com']]] + $template, 201);
        foreach (['ghost', 'wordpress-with-mysql', 'pgadmin', 'beszel', 'rybbit', 'appwrite', 'supabase'] as $type) {
            $call('POST', $url, ['type' => $type] + $place, 201);
        }
        $call('POST', $url, $template, 201, 'granted');
        $call('POST', $url, ['urls' => [['name' => 'missing', 'url' => 'https://b.example.com']]] + $template, 422);
        $call('POST', $url, ['urls' => [['name' => 'uptime-kuma', 'url' => 'https://taken.example.com']]] + $template, 409);
        $call('POST', $url, ['urls' => [['name' => 'uptime-kuma', 'url' => 'https://app.example.com']]] + $template, 409);
        $call('POST', $url, ['force_domain_override' => true, 'urls' => [['name' => 'uptime-kuma', 'url' => 'https://taken.example.com']]] + $template, 201);
        $call('POST', $url, ['server_uuid' => 'store-double', 'destination_uuid' => 'store-double-swarm'] + $template, 201);

        // A template with environment lines. No template of the release has them.
        $lines = "TITLE=a=b\r\n PADDED = x \rEMPTY=\n0\n\nNOVALUE\nTITLE=again\nADMIN=\$SERVICE_PASSWORD_64_ADMIN\nHEX=\$SERVICE_HEX_32_X\nUNKNOWN=\$SERVICE_NOTHING_X\nEARLY=\$SERVICE_SUPABASEANON_KEY\n"
            ."SERVICE_PASSWORD_JWT=0123456789abcdef0123456789abcdef\nANON=\$SERVICE_SUPABASEANON_KEY\nROLE=\$SERVICE_SUPABASESERVICE_KEY\nMODE=preview";
        Cache::forever(service_templates_cache_key(), ['fetched_at' => '2026-02-03T00:00:00+00:00', 'json' => json_encode([
            'with-lines' => ['compose' => base64_encode($web), 'envs' => base64_encode($lines)],
        ])]);
        $call('POST', $url, ['type' => 'with-lines'] + $place, 201);
        Cache::forget(service_templates_cache_key());

        // A custom Compose file
        foreach (['services: [', "services:\n  web:\n    image: nginx\n    volumes:\n      - \"/a;id:/b\"\n", "services:\n  \"web; id\":\n    image: nginx\n", 'just text', '{}'] as $yaml) {
            $call('POST', $url, $custom($yaml), 422);
        }
        foreach (['not base64!', base64_encode("\xff\xfe")] as $raw) {
            $call('POST', $url, ['docker_compose_raw' => $raw] + $place, 422);
        }
        $call('POST', $url, $custom($web, ['destination_uuid' => null]), 422);
        $call('POST', $url, $custom($web), 201);
        $call('POST', $url, $custom($web, ['name' => 'My stack', 'description' => 'x', 'connect_to_docker_network' => true, 'instant_deploy' => true, 'is_container_label_escape_enabled' => false, 'urls' => [['name' => 'web', 'url' => 'https://web.example.com'], ['name' => 'worker', 'url' => null]]]), 201);
        $call('POST', $url, $custom($web, ['urls' => [['name' => 'web', 'url' => 'https://dup.example.com'], ['name' => 'worker', 'url' => 'https://dup.example.com']]]), 422);
        $call('POST', $url, $custom($web, ['server_uuid' => 'store-sudo']), 201);
        $call('POST', $url, $custom($web, ['server_uuid' => 'store-down']), 201);
        $call->outside(ssh: [['match' => 'docker compose', 'exit_code' => 15, 'stderr' => 'services.web.image must be a string']]);
        $call('POST', $url, $custom($web), 422);
        $call->outside(ssh: [['match' => 'docker compose', 'exit_code' => 255, 'stderr' => 'Connection refused']]);
        $call->mayLog('SSH operation failed after all retries');
        $call('POST', $url, $custom($web), 201);
        $call->mayLog();
        $call->outside();
        $call->random(['docker_compose'], sameLength: false); // It has the generated name in lower case.
        $call('POST', $url, ['docker_compose_raw' => base64_encode($web)] + $place, 201);
    },
];
