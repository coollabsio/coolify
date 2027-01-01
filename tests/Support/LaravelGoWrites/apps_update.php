<?php

use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\DnsProviderZone;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use App\Models\PrivateKey;
use App\Models\Server;
use phpseclib3\Crypt\RSA;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Webhooks;

// PATCH /applications/{uuid}. The fixed uuids make the proxy labels comparable.
return [
    'fixtures' => function (object $f): void {
        $server = function (string $name, array $settings, array $proxy, array $more = []) use ($f): array {
            $server = Server::factory()->create($more + ['uuid' => "store-$name", 'team_id' => $f->team->id, 'name' => $name, 'ip' => '10.0.1.'.(10 + Server::query()->count())]);
            $server->settings->update(['is_reachable' => true, 'is_usable' => true] + $settings);
            $server->forceFill(['proxy' => $proxy + ['type' => 'TRAEFIK', 'status' => 'running']])->save();

            return ['destination_id' => $server->standaloneDockers()->sole()->id] + $f->location;
        };
        $caddy = fn (string $version) => ['type' => 'CADDY', 'last_saved_proxy_configuration' => "services:\n  caddy:\n    image: 'lucaslorentz/caddy-docker-proxy:$version-alpine'\n"];
        $places = [
            'caddy' => $server('caddy', ['generate_exact_labels' => true], $caddy('2.11')),
            'oldcaddy' => $server('oldcaddy', ['generate_exact_labels' => true], $caddy('2.8')),
            'traefik' => $server('traefik', ['generate_exact_labels' => true, 'traefik_certificate_resolver' => 'own'], [], ['detected_traefik_version' => 'v3.6.1']),
            'noproxy' => $server('noproxy', [], ['type' => 'NONE']),
        ];
        $app = fn (string $name, array $attributes = [], ?array $place = null) => Application::factory()->create($attributes + ($place ?? $f->location) + ['uuid' => "store-$name", 'name' => $name, 'git_repository' => 'https://git.example.com/acme/shop', 'git_branch' => 'main']);
        foreach ($places as $name => $place) {
            $app("on-$name", ['fqdn' => "https://$name.example.com"], $place);
        }
        $app('web', ['fqdn' => 'https://web.example.com:3000']);
        $app('own-labels', ['fqdn' => 'https://own-labels.example.com', 'custom_labels' => base64_encode('own=1')])->settings->update(['is_container_label_readonly_enabled' => false]);
        $app('taken', ['fqdn' => 'https://taken.example.com', 'docker_registry_image_name' => 'acme/taken'])->settings->update(['custom_container_name_prefix' => 'taken-prefix', 'custom_internal_name' => 'taken-name']);
        $app('image', ['build_pack' => 'dockerimage', 'docker_registry_image_name' => 'acme/runs']);
        $app('file', ['build_pack' => 'dockerfile', 'dockerfile' => "FROM nginx\n", 'health_check_enabled' => false]);
        $app('credentials', ['git_repository' => 'https://me:secret@git.example.com/acme/shop']);
        $app('archive')->forceFill(['is_archive_source' => true])->saveQuietly();
        $app('compose', ['build_pack' => 'dockercompose', 'docker_compose_raw' => "services:\n  web:\n    image: nginx\n  api:\n    image: nginx\n", 'docker_compose_domains' => '{"web":{"domain":"https://compose.example.com","redirect":"www"}}', 'domain_port_overrides' => ['https://compose.example.com' => 3000]]);
        $app('empty-compose', ['build_pack' => 'dockercompose']);

        $f->key = PrivateKey::forceCreate(['uuid' => 'store-key', 'name' => 'key', 'team_id' => $f->team->id, 'private_key' => RSA::createKey(2048)->toString('PKCS1')])->id;
        $app('deploy-key', ['private_key_id' => $f->key]);
        $github = ['api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'app_id' => 11, 'installation_id' => 22, 'client_id' => 'c', 'client_secret' => 's', 'webhook_secret' => 'w', 'is_public' => false, 'private_key_id' => $f->key];
        GithubApp::forceCreate(['id' => 0, 'uuid' => 'public-github', 'name' => 'Public GitHub', 'team_id' => 0, 'is_public' => true, 'is_system_wide' => true, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com']);
        $source = GithubApp::forceCreate($github + ['uuid' => 'store-github', 'name' => 'store', 'team_id' => $f->team->id]);
        GithubApp::forceCreate(['app_id' => null] + $github + ['uuid' => 'store-unfinished', 'name' => 'unfinished', 'team_id' => $f->team->id]);
        GithubApp::forceCreate($github + ['uuid' => 'other-github', 'name' => 'other', 'team_id' => $f->other->team->id]);
        $oauth = ['team_id' => $f->team->id, 'webhook_secret' => 'w', 'access_token' => 'a', 'refresh_token' => 'r', 'expires_at' => 2000000000];
        $gitea = ['api_url' => 'https://gitea.example.com/api/v1', 'html_url' => 'https://gitea.example.com'] + $oauth;
        $connected = GiteaApp::forceCreate($gitea + ['uuid' => 'store-gitea', 'name' => 'gitea']);
        $unconnected = GiteaApp::forceCreate(['access_token' => null] + $gitea + ['uuid' => 'store-unconnected', 'name' => 'unconnected']);
        $gitlab = GitlabApp::forceCreate(array_diff_key($oauth, ['webhook_secret' => 0]) + ['uuid' => 'store-gitlab', 'name' => 'gitlab', 'api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com', 'is_public' => false]);
        foreach (['github' => $source, 'gitea' => $connected, 'unconnected' => $unconnected, 'gitlab' => $gitlab] as $name => $app_) {
            $app("on-$name", ['git_repository' => 'acme/shop', 'repository_project_id' => 5])->forceFill(['source_id' => $app_->id, 'source_type' => $app_::class])->saveQuietly();
        }
        $app('public-github', ['git_repository' => 'acme/shop', 'source_id' => 0, 'source_type' => GithubApp::class]);
        $app('gone-source', ['source_id' => 999, 'source_type' => GithubApp::class]);
        ApplicationPreview::forceCreate(['uuid' => 'store-preview', 'application_id' => Application::firstWhere('uuid', 'store-web')->id, 'pull_request_id' => 1, 'pull_request_html_url' => 'https://git.example.com/1', 'is_same_repository' => true]);

        // example.com has automatic DNS, and Coolify made the record of one application.
        $token = IntegrationToken::forceCreate(['uuid' => 'store-dns', 'team_id' => $f->team->id, 'provider' => 'cloudflare', 'name' => 'DNS', 'token' => 'dns-secret', 'capabilities' => ['dns'], 'metadata' => ['automatic_dns' => true]]);
        $zone = DnsProviderZone::forceCreate(['uuid' => 'store-zone', 'integration_token_id' => $token->id, 'provider_zone_id' => 'zone', 'name' => 'managed.net']);
        $f->dns = $app('dns', ['fqdn' => 'https://old.managed.net']);
        ManagedDnsRecord::forceCreate(['uuid' => 'store-record', 'team_id' => $f->team->id, 'integration_token_id' => $token->id, 'dns_provider_zone_id' => $zone->id, 'provider_record_id' => 'r', 'type' => 'A', 'name' => 'old.managed.net', 'content' => '192.0.2.1', 'owned' => true])->addReference($f->dns);
    },
    'run' => function (object $f, Calls $call): void {
        $patch = fn (string $app, mixed $body, int $status = 200, string $role = 'root') => $call('PATCH', "/api/v1/applications/$app", $body, $status, $role);
        $own = $f->application->uuid;

        // Access
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404, 'granted' => 200, 'scopedResource' => 200, 'write' => 200] as $role => $status) {
            $patch($own, ['description' => "By $role"], $status, $role);
        }
        $patch('missing', ['name' => 'x'], 404);
        $patch($f->other->application->uuid, ['name' => 'x'], 404);
        $patch($own, ['instant_deploy' => true], 403, 'write');
        $patch($own, ['use_build_server' => true], 403, 'granted');
        $patch($own, ['redact_all_env_values_in_logs' => true], 200, 'granted');
        $patch($own, '{', 400);
        $patch($own, null, 400);

        // Fields
        $patch('store-web', ['name' => null, 'dockerfile' => base64_encode('FROM x')], 422);
        $patch('store-web', ['custom_nginx_configuration' => 'not base64', 'unknown' => 1], 422);
        $patch('store-web', ['custom_nginx_configuration' => base64_encode("\xff\xfe")], 422);
        $patch('store-web', [
            'name' => 'x<', 'fqdn' => 'x', 'project_uuid' => 'x', 'github_app_uuid' => 1, 'watch_paths' => ['x'], 'http_basic_auth_password' => str_repeat('a', 73), 'include_source_commit_in_build' => 'x',
            'is_preview_deployments_enabled' => 'x', 'ports_exposes' => 'x', 'git_repository' => 'ftp://x', 'build_pack' => 'dockerimage', 'docker_compose_domains' => [['name' => 'web', 'x' => 1]], 'replicas' => 0,
            'manual_webhook_secret_github' => 'short', 'health_check_path' => 'a b', 'custom_docker_build_options' => 'a;b', 'domains' => 'https://free.example.com',
        ], 422);
        $patch('store-web', ['domains' => 'ftp://x.example.com'], 422);
        $patch('store-web', ['ports_mappings' => '80:80,80:81'], 422);
        $patch('store-web', ['http_basic_auth_hash_algorithm' => 'argon2id'], 422);
        $patch('store-web', ['custom_labels' => 'x=y'], 422);
        $patch('store-web', ['is_raw_compose_deployment_enabled' => true], 422);
        $patch('store-web', [], 400);
        $patch('store-web', [
            'name' => 'New web', 'description' => 'All fields', 'git_branch' => 'next', 'git_commit_sha' => 'abc123', 'install_command' => 'npm ci', 'build_command' => ' npm run build', 'start_command' => 'npm start',
            'ports_mappings' => '8080:80', 'custom_network_aliases' => 'web,api', 'base_directory' => '/app', 'publish_directory' => '/dist/', 'health_check_enabled' => true, 'health_check_port' => 3000, 'limits_cpus' => '2',
            'custom_docker_run_options' => '--cap-add NET_ADMIN', 'post_deployment_command' => 'ls', 'watch_paths' => "/src/**\n", 'manual_webhook_secret_gitea' => str_repeat('s', 32), 'docker_compose_location' => '/compose.yaml',
            'custom_nginx_configuration' => base64_encode("server {\n}\n"), 'preview_url_template' => '{{pr_id}}.{{domain}}', 'max_restart_count' => 3, 'docker_registry_image_name' => 'acme/web', 'docker_registry_image_tag' => '1',
            'stop_grace_period' => 60, 'docker_images_to_keep' => 5, 'gpu_options' => "a=b\nc=d", 'custom_internal_name' => 'own-name',
        ]);
        $patch('store-web', ['name' => 'New web', 'docker_images_to_keep' => '5']);
        $patch('store-web', ['ports_mappings' => null, 'custom_nginx_configuration' => null, 'publish_directory' => null, 'custom_internal_name' => null, 'custom_network_aliases' => null, 'stop_grace_period' => null, 'is_preview_deployments_enabled' => null]);
        $patch('store-web', ['is_static' => true, 'is_spa' => true, 'use_build_server' => true, 'use_build_secrets' => false, 'is_auto_deploy_enabled' => false, 'is_preview_deployments_enabled' => true, 'connect_to_docker_network' => true, 'is_container_label_escape_enabled' => false, 'is_preserve_repository_enabled' => true, 'include_source_commit_in_build' => true]);
        $patch('store-web', ['is_container_label_escape_enabled' => 'yes'], 422);
        $patch('store-web', ['is_static' => false, 'is_container_label_escape_enabled' => 1, 'ports_exposes' => null]);
        $patch('store-web', ['ports_exposes' => '4000']);

        // Names, replicas and load balancer
        $patch('store-web', ['custom_container_name_prefix' => 'taken-prefix'], 422);
        $patch('store-web', ['custom_internal_name' => 'taken-name'], 422);
        $patch('store-web', ['custom_internal_name' => 'x', 'is_consistent_container_name_enabled' => false], 422);
        $patch('store-taken', ['custom_container_name_prefix' => 'taken-prefix', 'custom_internal_name' => 'taken-name']);
        $patch('store-taken', ['replicas' => 2], 422);
        $patch('store-web', ['docker_registry_image_name' => 'acme/taken'], 422);
        $patch('store-image', ['docker_registry_image_name' => 'acme/taken', 'build_pack' => 'dockerfile'], 422);
        $patch('store-image', ['docker_registry_image_name' => 'acme/taken', 'docker_registry_image_tag' => '2']);
        $patch('store-compose', ['replicas' => 2], 422);
        $patch('store-on-caddy', ['load_balancer_strategy' => 'least_time'], 422);
        $patch('store-web', ['load_balancer_strategy' => 'client_ip']);

        $patch('store-web', ['replicas' => 2], 422);
        $patch('store-web', ['is_consistent_container_name_enabled' => false]);

        // Labels of each proxy
        foreach (['store-on-traefik', 'store-on-caddy', 'store-on-oldcaddy', 'store-web', 'store-on-noproxy'] as $app) {
            $patch($app, ['domains' => "https://$app.example.org:8080/api,http://www.$app.example.org", 'noindex_domains' => ["http://www.$app.example.org", 'https://x.example.org'], 'redirect' => 'www']);
            $patch($app, ['is_force_https_enabled' => false]);
            $patch($app, ['is_force_https_enabled' => false, 'ip_allowlist' => '10.0.0.0/8']);
            $patch($app, ['is_gzip_enabled' => false, 'is_stripprefix_enabled' => false, 'is_permanent_redirect_enabled' => true]);
            $patch($app, ['traefik_certificate_resolver' => 'none', 'is_force_https_enabled' => true, 'redirect' => 'both']);
            $patch($app, ['replicas' => 3]);
            $patch($app, ['load_balancer_strategy' => 'round_robin', 'is_sticky_session_enabled' => true, 'sticky_session_cookie_name' => 'session', 'sticky_session_max_age' => 3600]);
            if ($app !== 'store-web') {
                $patch($app, ['load_balancer_strategy' => 'least_connections']);
                $patch($app, ['load_balancer_strategy' => 'client_ip']);
            }
            $patch($app, ['noindex_domains' => null, 'traefik_certificate_resolver' => null]);
            $patch($app, ['ports_exposes' => '5000,6000', 'description' => 'x']);
        }
        $patch('store-on-traefik', ['load_balancer_strategy' => 'least_time']);
        $patch('store-web', ['domains' => null]);
        $patch('store-own-labels', ['custom_labels' => base64_encode("a=b\nc=d"), 'domains' => 'https://changed.example.com']);
        $patch('store-own-labels', ['is_container_label_readonly_enabled' => true]);

        // Domain conflicts
        $patch('store-web', ['domains' => 'https://taken.example.com,https://free.example.com'], 409);
        $patch('store-taken', ['domains' => 'https://taken.example.com']);
        $patch('store-on-noproxy', ['domains' => 'https://taken.example.com', 'name' => 'no proxy']);
        $patch('store-web', ['domains' => 'https://taken.example.com', 'force_domain_override' => true]);

        // Basic authentication has a random salt.
        $call->random(['custom_labels', 'config_hash']);
        $patch('store-web', ['is_http_basic_auth_enabled' => true], 422);
        $patch('store-web', ['is_http_basic_auth_enabled' => true, 'http_basic_auth_username' => 'me'], 422);
        foreach (['store-web', 'store-on-caddy', 'store-on-traefik', 'store-on-oldcaddy'] as $app) {
            $patch($app, ['is_http_basic_auth_enabled' => true, 'http_basic_auth_username' => 'me', 'http_basic_auth_password' => 'secret', 'http_basic_auth_bcrypt_cost' => 4]);
        }
        $patch('store-on-caddy', ['http_basic_auth_hash_algorithm' => 'argon2id', 'http_basic_auth_argon2id_memory_cost' => 8192, 'http_basic_auth_argon2id_time_cost' => 1]);
        $call->random([]);
        $patch('store-on-caddy', ['is_http_basic_auth_enabled' => false]);

        // DNS
        $patch('store-dns', ['domains' => 'https://new.managed.net']);
        $patch('store-dns', ['domains' => 'https://new.managed.net,https://more.managed.net/x'], 200, 'granted');

        // Docker Compose
        $domains = fn (array ...$items) => ['docker_compose_domains' => $items];
        $patch('store-web', $domains(['name' => 'web', 'domain' => 'https://a.example.com']), 422);
        $patch('store-empty-compose', $domains(['name' => 'web', 'domain' => 'https://a.example.com']), 422);
        $patch('store-compose', ['domains' => 'https://a.example.com'], 422);
        $patch('store-compose', $domains(['name' => 'web', 'domain' => 'https://a.example.com,https://b.example.com'], ['name' => 'api', 'domain' => 'https://a.example.com']), 422);
        $patch('store-compose', $domains(['name' => 'web', 'domain' => 'https://taken.example.com']), 409);
        $patch('store-compose', $domains(['name' => 'web', 'domain' => 'https://compose.example.com'], ['name' => 'api', 'domain' => 'https://api.example.com:8080/x', 'redirect' => 'non-www'], ['name' => 'missing', 'domain' => 'https://m.example.com']));
        $patch('store-compose', $domains(['name' => 'web', 'domain' => 'https://compose.example.com:4000', 'redirect' => null]));
        $patch('store-compose', $domains(['name' => 'missing', 'domain' => 'https://m.example.com']));
        $patch('store-compose', ['docker_compose_domains' => null]);
        $patch('store-compose', $domains(['name' => 'web', 'domain' => null]));
        $patch('store-compose', ['is_raw_compose_deployment_enabled' => true, 'docker_compose_custom_start_command' => 'docker compose up -d']);
        $patch('store-compose', ['ip_allowlist' => '10.0.0.0/8'], 422);
        $patch('store-compose', ['is_http_basic_auth_enabled' => true, 'http_basic_auth_username' => 'me', 'http_basic_auth_password' => 'secret'], 422);
        $patch('store-compose', ['is_raw_compose_deployment_enabled' => false, 'ip_allowlist' => '10.0.0.0/8']);
        $patch('store-compose', ['is_raw_compose_deployment_enabled' => true], 422);
        $patch('store-compose', ['is_raw_compose_deployment_enabled' => true, 'ip_allowlist' => null]);
        $patch('store-compose', ['build_pack' => 'nixpacks', 'is_raw_compose_deployment_enabled' => false]);

        // Dockerfile and its HEALTHCHECK
        $file = fn (string $text, array $more = []) => ['dockerfile' => base64_encode($text)] + $more;
        foreach (['FROM x', '', base64_encode("\xff\xfe"), base64_encode('  '), null, 5] as $wrong) {
            $patch('store-file', ['dockerfile' => $wrong], 422);
        }
        foreach ([
            "FROM nginx\nHEALTHCHECK --interval=1m30s --timeout=1.5m --start-period=\"2m15s\" --retries=4 \\\n # no\n  CMD curl -f http://localhost/",
            "FROM nginx\nHEALTHCHECK NONE",
            "# escape=`\r\nFROM a AS one\r\nHEALTHCHECK --interval=0 --timeout=300ms `\r\n --retries=+0 CMD x\r\nFROM One\r\nRUN x",
            "FROM a as one\nHEALTHCHECK --interval=1x --timeout=3000000h --retries=-2 CMD x\nFROM scratch\nRUN x",
            "FROM --platform=linux/amd64 a\nHEALTHCHECK --interval=+7 --timeout=.5h --start-period=1h2m3s CMD x",
        ] as $text) {
            $patch('store-file', $file($text));
        }
        $patch('store-file', $file("FROM a AS one\nHEALTHCHECK --interval=9s CMD x\nFROM b AS two", ['dockerfile_target_build' => 'ONE']));
        $patch('store-file', $file("FROM a AS one\nHEALTHCHECK --interval=11s CMD x", ['health_check_enabled' => true]));
        $patch('store-file', $file("FROM a AS one\n"));
        $patch('store-file', ['build_pack' => 'static']);

        // Git repository and credentials
        $patch('store-web', ['git_repository' => 'https://git.example.com/acme/other.git']);
        $patch('store-web', ['git_repository' => 'acme/path']);
        $patch('store-web', ['git_repository' => null], 422);
        $patch('store-credentials', ['git_repository' => 'https://git.example.com/acme/shop'], 200, 'write');
        $patch('store-credentials', ['git_repository' => 'https://git.example.com/acme/shop']);
        $patch('store-credentials', ['git_https_username' => 'me'], 422);
        $patch('store-credentials', ['git_https_username' => 'me', 'git_https_password' => 'secret']);
        $patch('store-credentials', ['git_https_username' => 'you']);
        $patch('store-credentials', ['git_https_password' => null]);
        foreach (['store-deploy-key', 'store-on-github'] as $app) {
            $patch($app, ['git_https_password' => 'secret'], 422);
        }
        $patch('store-gone-source', ['git_https_password' => 'secret']);

        // Git sources
        $token = ['match' => '/access_tokens', 'status' => 201, 'body' => ['token' => 'installation-secret', 'expires_at' => '2030-01-01T00:00:00Z']];
        $answer = fn (mixed $body, int $status = 200) => $call->outside(http: [$token, ['match' => '/repos/', 'body' => $body, 'status' => $status], ['match' => '/projects/', 'body' => $body, 'status' => $status]]);
        $patch('store-web', ['github_app_uuid' => 'store-github', 'gitea_app_uuid' => 'store-gitea'], 422);
        foreach (['store-image', 'store-deploy-key'] as $app) {
            $patch($app, ['github_app_uuid' => 'store-github'], 422);
        }
        foreach (['missing', 'other-github', 'store-unfinished'] as $source) {
            $patch('store-web', ['github_app_uuid' => $source], 404);
        }
        $patch('store-web', ['gitea_app_uuid' => 'store-unconnected'], 404);
        $patch('store-web', ['github_app_uuid' => 'store-github'], 403, 'granted');
        $answer(['id' => 90, 'owner' => ['login' => 'acme']]);
        $patch('store-web', ['github_app_uuid' => 'store-github', 'git_repository' => 'https://github.com/acme/shop.git']);
        $patch('store-web', ['github_app_uuid' => 'store-github'], 200, 'granted');
        $patch('store-web', ['git_repository' => 'https://elsewhere.example.com/acme/shop'], 422);
        $patch('store-web', ['git_repository' => 'acme/second']);
        $patch('store-web', ['gitea_app_uuid' => 'store-gitea', 'git_repository' => 'https://gitea.example.com/acme/shop.git']);
        $patch('store-web', ['github_app_uuid' => 'public-github', 'git_repository' => 'acme/public']);
        $patch('store-public-github', ['git_repository' => 'https://github.com/acme/second']);
        $patch('store-on-gitlab', ['git_repository' => 'https://gitlab.com/group/sub/shop']);
        $patch('store-on-gitea', ['git_repository' => 'acme/second']);
        $patch('store-on-unconnected', ['git_repository' => 'acme/second'], 404);
        $answer(['message' => 'No'], 500);
        foreach (['store-on-github', 'store-on-gitlab', 'store-on-gitea'] as $app) {
            $patch($app, ['git_repository' => 'acme/third'], 400);
        }

        // Archive sites and locked applications
        $patch('store-archive', ['git_branch' => 'x'], 422);
        $patch('store-archive', ['name' => 'site', 'is_spa' => true]);

        // Deployment at once
        $patch('store-web', ['instant_deploy' => true]);
        $patch('store-web', ['instant_deploy' => true, 'git_commit_sha' => 'HEAD']);

        Webhooks::configLink($f, ['webhook_secret' => null]);
        Application::where('uuid', 'store-web')->update(['config_key' => 'web']);
        $patch('store-web', ['name' => 'locked'], 403);
    },
];
