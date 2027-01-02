<?php

use App\Models\Application;
use App\Models\Server;
use App\Models\StandaloneDocker;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

// POST /applications/dockerimage and /applications/dockerfile, and the checks that every kind shares.
return [
    'fixtures' => function (object $f): void {
        $server = fn (string $name, array $settings = [], array $proxy = [], array $more = []) => tap(
            Server::factory()->create($more + ['uuid' => "store-$name", 'team_id' => $f->team->id, 'name' => $name, 'ip' => '10.0.1.'.(10 + Server::query()->count())]),
            function (Server $server) use ($settings, $proxy): void {
                $server->settings->update(['is_reachable' => true, 'is_usable' => true] + $settings);
                $server->forceFill(['proxy' => $proxy + ['type' => 'TRAEFIK', 'status' => 'running']])->save();
            },
        );
        $f->build = $server('build', ['server_role' => 'build']);
        $f->empty = $server('empty');
        $f->empty->standaloneDockers()->delete();
        $f->two = $server('two');
        StandaloneDocker::forceCreate(['uuid' => 'store-second', 'name' => 'second', 'network' => 'second', 'server_id' => $f->two->id]);
        $f->caddy = $server('caddy', ['generate_exact_labels' => true, 'wildcard_domain' => 'https://apps.example.com'], ['type' => 'CADDY', 'last_saved_proxy_configuration' => "services:\n  caddy:\n    image: 'lucaslorentz/caddy-docker-proxy:2.11-alpine'\n"]);
        $f->traefik = $server('traefik', ['generate_exact_labels' => true, 'traefik_certificate_resolver' => 'own'], [], ['detected_traefik_version' => 'v3.4.1']);
        $f->unknown = $server('unknown');
        $f->noproxy = $server('noproxy', [], ['type' => 'NONE']);
        $f->taken = Application::factory()->create($f->location + ['uuid' => 'store-taken', 'name' => 'taken', 'fqdn' => 'https://taken.example.com', 'build_pack' => 'dockerfile', 'docker_registry_image_name' => 'acme/taken']);
        $f->taken->settings->update(['custom_container_name_prefix' => 'taken-prefix', 'custom_internal_name' => 'taken-name']);
        Application::factory()->create($f->location + ['uuid' => 'store-image', 'name' => 'image', 'build_pack' => 'dockerimage', 'docker_registry_image_name' => 'acme/runs']);
        // Resources that a token with a grant on the project cannot change
        $elsewhere = ['environment_id' => $f->elsewhere->environments()->sole()->id] + $f->location;
        $hidden = fn (string $name, array $attributes) => Application::factory()->create($attributes + $elsewhere + ['uuid' => "store-$name", 'name' => $name]);
        $hidden('hidden-image', ['build_pack' => 'dockerimage', 'docker_registry_image_name' => 'acme/hidden']);
        $hidden('hidden-build', ['docker_registry_image_name' => 'acme/hidden-build']);
        $compose = $hidden('hidden-compose', ['build_pack' => 'dockercompose', 'docker_compose_raw' => "services:\n  web:\n    image: 'ghcr.io/acme/web:\${TAG:-1}'\n  job:\n    image: 'ghcr.io/acme/\${NAME}'\n"]);
        $compose->environment_variables()->create(['key' => 'NAME', 'value' => 'job:2', 'is_preview' => false]);
        Fixtures::database($f, 'redis', ['environment_id' => $elsewhere['environment_id'], 'image' => 'acme/redis:7']);
    },
    'run' => function (object $f, Calls $call): void {
        $call->random(['manual_webhook_secret_github', 'manual_webhook_secret_gitlab', 'manual_webhook_secret_bitbucket', 'manual_webhook_secret_gitea']);
        $url = '/api/v1/applications/dockerimage';
        $place = ['project_uuid' => $f->project->uuid, 'server_uuid' => $f->server->uuid, 'environment_name' => $f->environment->name];
        $new = $place + ['docker_registry_image_name' => 'nginx', 'ports_exposes' => '80', 'name' => 'web'];
        $plain = $new + ['autogenerate_domain' => false];

        // Access
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
            $call('POST', $url, $plain, $status, $role);
        }
        $call('POST', $url, $plain + ['instant_deploy' => true], 403, 'write');
        $call('POST', $url, ['tags' => ['brand-new']] + $plain, 403, 'granted');
        $call('POST', $url, ['use_build_server' => true] + $plain, 403, 'granted');
        $call('POST', $url, ['server_uuid' => $f->empty->uuid] + $plain, 403, 'granted');

        // The hash of the configuration is equal while the labels have no generated value.
        $call('POST', $url, $plain, 201);
        $call('POST', $url, ['tags' => ['store-tag']] + $plain, 201, 'granted');
        $call('POST', $url, $plain, 201, 'scoped');
        $call('POST', $url, ['tags' => ['Blue', '<b>green</b>', 'store-tag'], 'environment_name' => null, 'environment_uuid' => $f->environment->uuid] + $plain, 201, 'write');

        // Request
        $call('POST', $url, '{', 400);
        $call('POST', $url, null, 400);
        $call('POST', $url, ['name' => 'x'], 422);
        $call('POST', $url, ['name' => 'x<', 'description' => ['a'], 'project_uuid' => 1, 'destination_uuid' => 2, 'is_http_basic_auth_enabled' => 'x', 'http_basic_auth_password' => str_repeat('a', 73), 'autogenerate_domain' => 'x', 'tags' => ['a', 1], 'fqdn' => 'https://a.example.com', 'unknown' => 1], 422);
        $call('POST', $url, ['tags' => ['  a  ']] + $plain, 422);
        $call('POST', $url, ['git_https_username' => 'x'] + $plain, 422);
        $call('POST', $url, ['docker_compose_raw' => ['x']] + $plain, 422);
        $call('POST', $url, ['docker_compose_raw' => "services:\n  'a;b':\n    image: nginx\n"] + $plain, 422);
        $call('POST', $url, ['environment_name' => null] + $plain, 422);
        $call('POST', $url, ['is_raw_compose_deployment_enabled' => true] + $plain, 422);
        $call('POST', $url, ['custom_nginx_configuration' => 'not base64'] + $plain, 422);
        $call('POST', $url, ['custom_nginx_configuration' => base64_encode("\xff\xfe")] + $plain, 422);

        // Place
        $call('POST', $url, ['project_uuid' => 'missing'] + $plain, 404);
        $call('POST', $url, ['project_uuid' => $f->other->project->uuid] + $plain, 404);
        $call('POST', $url, ['environment_name' => 'missing'] + $plain, 404);
        $call('POST', $url, ['server_uuid' => $f->other->server->uuid] + $plain, 404);
        $call('POST', $url, ['server_uuid' => $f->build->uuid] + $plain, 422);
        $call('POST', $url, ['server_uuid' => $f->empty->uuid] + $plain, 400);
        $call('POST', $url, ['server_uuid' => $f->two->uuid] + $plain, 400);
        $call('POST', $url, ['server_uuid' => $f->two->uuid, 'destination_uuid' => $f->destination->uuid] + $plain, 422);
        $call('POST', $url, ['server_uuid' => $f->two->uuid, 'destination_uuid' => 'store-second'] + $plain, 201);

        // Names, replicas and load balancer
        foreach (['store-application', 'Taken Prefix', 'taken-name', ['x']] as $prefix) {
            $call('POST', $url, ['custom_container_name_prefix' => $prefix] + $plain, 422);
        }
        $call('POST', $url, ['custom_internal_name' => 'taken-name'] + $plain, 422);
        $call('POST', $url, ['custom_internal_name' => 'own', 'is_consistent_container_name_enabled' => false] + $plain, 422);
        $call('POST', $url, ['custom_internal_name' => 'own'] + $plain, 201);
        $call('POST', $url, ['custom_container_name_prefix' => 'My App!'] + $plain, 201);
        foreach ([['ports_mappings' => '80:80'], ['custom_internal_name' => 'other-own'], ['custom_docker_run_options' => '--ip 10.0.0.9']] as $fields) {
            $call('POST', $url, $fields + ['replicas' => 2] + $plain, 422);
        }
        foreach (['least_connections', 'least_time', 'client_ip'] as $strategy) {
            $call('POST', $url, ['server_uuid' => $f->unknown->uuid, 'load_balancer_strategy' => $strategy] + $plain, 422);
        }
        $call('POST', $url, ['server_uuid' => $f->traefik->uuid, 'load_balancer_strategy' => 'least_time'] + $plain, 422);
        $call('POST', $url, ['server_uuid' => $f->caddy->uuid, 'load_balancer_strategy' => 'least_time'] + $plain, 422);

        // Rules of the fields
        $wrong = [
            'git_branch' => 'a b', 'is_static' => 'x', 'use_build_secrets' => 'x', 'ip_allowlist' => '10.0.0.1, x/33', 'traefik_certificate_resolver' => 'a b',
            'gpu_driver' => 1, 'gpu_count' => 'some', 'gpu_options' => 'x', 'custom_internal_name' => '-a', 'custom_container_name_prefix' => str_repeat('a', 31),
            'max_restart_count' => -1, 'stop_grace_period' => 0, 'rolling_update_drain_seconds' => 301, 'docker_images_to_keep' => 'x', 'static_image' => 'apache',
            'domains' => 'ftp://x.example.com', 'noindex_domains' => 'x', 'redirect' => 'x', 'git_commit_sha' => '-x', 'docker_registry_image_name' => 'Nginx',
            'docker_registry_image_tag' => '-x', 'install_command' => 'a; b', 'ports_exposes' => 'x', 'ports_mappings' => 'x', 'replicas' => 0,
            'load_balancer_strategy' => 'x', 'sticky_session_cookie_name' => 'A', 'sticky_session_max_age' => 1, 'base_directory' => 'a b', 'publish_directory' => '/..',
            'health_check_type' => 'x', 'health_check_command' => 'a|b', 'health_check_path' => 'a b', 'health_check_port' => 0, 'health_check_host' => 'a b',
            'health_check_method' => 'PUT', 'health_check_return_code' => 1, 'health_check_scheme' => 'ftp', 'health_check_response_text' => "a\nb",
            'health_check_interval' => 'x', 'limits_cpus' => 'x', 'limits_cpuset' => 'x', 'limits_memory' => 1, 'limits_cpu_shares' => 'x',
            'custom_docker_run_options' => '`x`', 'custom_docker_build_options' => '--network host', 'post_deployment_command_container' => 'a b',
            'manual_webhook_secret_github' => 'short', 'dockerfile_location' => 'a b', 'dockerfile_target_build' => 'a b', 'docker_compose_domains' => 'x',
            'http_basic_auth_hash_algorithm' => 'md5', 'http_basic_auth_bcrypt_cost' => 3, 'http_basic_auth_argon2id_memory_cost' => 1, 'http_basic_auth_argon2id_time_cost' => 13,
        ];
        $call('POST', $url, $wrong + $plain, 422);
        foreach (['a;b', '--build-arg', "--build-arg 'x", '--pull=x', '--build-arg A={{X}}', '--label=""', "--label \x01"] as $options) {
            $call('POST', $url, ['custom_docker_build_options' => $options] + $plain, 422);
        }
        foreach (['[::1', '1.2.3.4.5', 'a_b', '[10.0.0.1]'] as $host) {
            $call('POST', $url, ['health_check_host' => $host] + $plain, $host === '[::1' || $host === '[10.0.0.1]' ? 422 : 201);
        }
        foreach (['http://localhost', 'https://a.example.com:70000', 'https://a.example.com/$(x)', 'https://ok.example.com,x'] as $domains) {
            $call('POST', $url, compact('domains') + $plain, 422);
        }
        foreach (['nginx:sha256:'.str_repeat('a', 64), 'nginx:$(x)', 'nginx@sha256:abc', null] as $image) {
            $call('POST', $url, ['docker_registry_image_name' => $image] + $plain, $image === 'nginx@sha256:abc' ? 201 : 422);
        }
        $call('POST', $url, ['http_basic_auth_hash_algorithm' => 'argon2id'] + $plain, 422);
        $call('POST', $url, ['ports_mappings' => '80:80,81:81/tcp,80:82'] + $plain, 422);
        $call('POST', $url, ['ports_mappings' => '80:80,80:80/udp,127.0.0.1:80:80'] + $plain, 201);
        $call('POST', $url, ['custom_labels' => 'x=y'] + $plain, 422);
        $call('POST', $url, ['custom_labels' => null] + $plain, 422);

        // All fields of the application and its settings
        $call('POST', $url, [
            'description' => 'All fields', 'git_commit_sha' => 'abc123', 'docker_registry_image_tag' => '${TAG:-1.2}', 'install_command' => 'npm ci', 'build_command' => 'npm run build',
            'start_command' => ' npm start ', 'ports_exposes' => '3000,3001', 'custom_network_aliases' => 'web, api,web', 'base_directory' => '/app', 'publish_directory' => '/dist',
            'health_check_enabled' => true, 'health_check_type' => 'cmd', 'health_check_command' => 'curl -f http://localhost/', 'health_check_path' => '/up', 'health_check_port' => 3000,
            'health_check_host' => '[::1]', 'health_check_method' => 'HEAD', 'health_check_return_code' => 204, 'health_check_scheme' => 'https', 'health_check_response_text' => 'ok',
            'health_check_interval' => 10, 'health_check_timeout' => '7', 'health_check_retries' => 3, 'health_check_start_period' => 1, 'limits_memory' => '512m', 'limits_memory_swap' => '1g',
            'limits_memory_swappiness' => 10, 'limits_memory_reservation' => '256m', 'limits_cpus' => '1.5', 'limits_cpuset' => '0-1', 'limits_cpu_shares' => 512,
            'custom_docker_run_options' => '--cap-add NET_ADMIN', 'custom_docker_build_options' => '--build-arg "A=b c" --pull --platform linux/amd64', 'post_deployment_command' => 'php artisan migrate; echo ok',
            'post_deployment_command_container' => 'web', 'pre_deployment_command' => 'ls', 'pre_deployment_command_container' => 'web', 'manual_webhook_secret_github' => str_repeat('s', 32),
            'redirect' => 'www', 'dockerfile' => 'ignored?', 'dockerfile_location' => '/Dockerfile.prod', 'dockerfile_target_build' => 'final', 'docker_compose_location' => '/compose.yaml',
            'watch_paths' => "/src/**\n!/docs/**", 'use_build_server' => false, 'use_build_secrets' => false, 'static_image' => 'nginx:alpine', 'custom_nginx_configuration' => base64_encode("server {\n}\n"),
            'is_http_basic_auth_enabled' => false, 'http_basic_auth_username' => 'admin', 'http_basic_auth_password' => 'secret', 'http_basic_auth_hash_algorithm' => 'bcrypt', 'http_basic_auth_bcrypt_cost' => 5,
            'http_basic_auth_argon2id_memory_cost' => 8192, 'http_basic_auth_argon2id_time_cost' => 2, 'ip_allowlist' => "10.0.0.0/8\n 192.0.2.1", 'load_balancer_strategy' => 'round_robin',
            'is_sticky_session_enabled' => true, 'sticky_session_cookie_name' => 'session', 'sticky_session_max_age' => 3600, 'connect_to_docker_network' => true, 'is_container_label_escape_enabled' => false,
            'preview_url_template' => '{{pr_id}}.{{domain}}', 'max_restart_count' => 3, 'is_static' => true, 'is_spa' => true, 'is_auto_deploy_enabled' => false, 'is_force_https_enabled' => false,
            'is_preview_deployments_enabled' => true, 'is_preserve_repository_enabled' => true, 'noindex_domains' => ['https://a.example.com'], 'replicas' => 1,
            'is_git_submodules_enabled' => false, 'is_git_lfs_enabled' => '0', 'is_git_shallow_clone_enabled' => 0, 'is_auto_cancel_queued_deployments_enabled' => true, 'disable_build_cache' => true,
            'inject_build_args_to_dockerfile' => false, 'include_source_commit_in_build' => true, 'include_network_hosts_in_build' => true, 'is_env_sorting_enabled' => true, 'redact_all_env_values_in_logs' => true,
            'include_coolify_default_variables' => false, 'is_pr_deployments_public_enabled' => true, 'use_production_values_in_previews' => true, 'stop_grace_period' => 60, 'rolling_update_drain_seconds' => 0,
            'docker_images_to_keep' => 5, 'is_gzip_enabled' => false, 'is_stripprefix_enabled' => false, 'is_permanent_redirect_enabled' => true, 'traefik_certificate_resolver' => 'custom',
            'is_log_drain_enabled' => true, 'is_gpu_enabled' => true, 'gpu_driver' => 'nvidia', 'gpu_count' => 'all', 'gpu_device_ids' => '0,1', 'gpu_options' => "a=b\nc=d", 'is_consistent_container_name_enabled' => false, 'is_image_scan_enabled' => false,
        ] + $plain, 201);

        // Labels that the request sets
        $labels = base64_encode("traefik.enable=true\nx=y");
        $call('POST', $url, ['custom_labels' => $labels, 'is_container_label_readonly_enabled' => false, 'domains' => 'https://Own.example.com/, https://www.own.example.com:3000'] + $plain, 201);
        $call('POST', $url, ['custom_labels' => base64_encode($labels), 'is_container_label_readonly_enabled' => false] + $plain, 201);

        // Names of images
        foreach ([['Registry.example.com:5000/acme/web:2.1', null], ['registry.example.com:5000/acme/web:2.1', null], ['nginx', 'latest'], ['nginx@sha256:'.str_repeat('a', 64), null], ['nginx', str_repeat('b', 64)], ['nginx@sha256', str_repeat('b', 64)], ['nginx@sha256', 'abc'], ['nginx@sha256', str_repeat('g', 64)], ['nginx@sha256:'.str_repeat('a', 64), 'latest'], ['nginx', '$TAG'], ['nginx:1', '2']] as [$image, $tag]) {
            $call('POST', $url, ['docker_registry_image_name' => $image, 'docker_registry_image_tag' => $tag] + $plain, str_contains($image, 'Registry') || in_array($tag, ['abc', str_repeat('g', 64), '2'], true) || $tag === 'latest' && $image !== 'nginx' ? 422 : 201);
        }

        // Domain conflicts
        $call('POST', $url, ['domains' => 'http://taken.example.com:3000/,https://free.example.com'] + $plain, 409);

        // From here the labels hold the generated uuid.
        $call->random(['config_hash', 'custom_labels']);
        $call('POST', $url, ['domains' => 'http://taken.example.com', 'server_uuid' => $f->noproxy->uuid] + $plain, 201);
        $call('POST', $url, ['domains' => 'https://taken.example.com', 'force_domain_override' => true] + $plain, 201);
        $call('POST', $url, ['domains' => 'https://a.example.com:3000/api,http://b.example.com', 'noindex_domains' => ['http://b.example.com', 'http://c.example.com']] + $plain, 201);
        $call('POST', $url, $new, 201);
        $call('POST', $url, ['server_uuid' => $f->caddy->uuid] + $new, 201);
        $call('POST', $url, ['server_uuid' => $f->noproxy->uuid] + $new, 201);

        // Deployment at once
        $call('POST', $url, ['instant_deploy' => true] + $new, 201);
        $call('POST', $url, ['instant_deploy' => 'false', 'domains' => ''] + $new, 201);

        // Dockerfile
        $call->random(['name'], false);
        $url = '/api/v1/applications/dockerfile';
        $place += ['autogenerate_domain' => false];
        $file = fn (string $text) => ['dockerfile' => base64_encode($text)] + $place;
        $call('POST', $url, $place, 422);
        $call('POST', $url, ['dockerfile' => 'FROM nginx'] + $place, 422);
        $call('POST', $url, ['dockerfile' => base64_encode("\xff\xfe")] + $place, 422);
        $call('POST', $url, $file("FROM nginx\nEXPOSE 3000/tcp 4000\nEXPOSE 1"), 201);
        $call('POST', $url, $file("FROM nginx\n  EXPOSE \$PORT"), 201);
        $call('POST', $url, $file('FROM nginx'), 201);
        $call('POST', $url, ['ports_exposes' => '8080', 'instant_deploy' => true, 'docker_registry_image_name' => 'acme/new', 'is_static' => true] + $file("FROM nginx\nEXPOSE 3000"), 201);
        foreach (['docker.io/acme/taken', 'acme/runs', 'acme/new'] as $image) {
            $call('POST', $url, ['docker_registry_image_name' => $image] + $file('FROM nginx'), $image === 'acme/runs' ? 201 : 422);
        }
        foreach (['acme/hidden', 'acme/hidden-build', 'ghcr.io/acme/web', 'ghcr.io/acme/job', 'index.docker.io/acme/redis'] as $image) {
            $call('POST', $url, ['docker_registry_image_name' => $image] + $file('FROM nginx'), 403, 'granted');
            $call('POST', $url, ['docker_registry_image_name' => $image] + $file('FROM nginx'), $image === 'acme/hidden-build' ? 422 : 201);
        }
        $call('POST', $url, $file('FROM nginx'), 403, 'member');
    },
];
