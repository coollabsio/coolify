<?php

use App\Models\Application;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\ServiceApplication;
use phpseclib3\Crypt\RSA;
use Tests\Support\LaravelGoWrites\Support\Calls;

// POST /applications/public, private-deploy-key, private-github-app and private-gitea-app
return [
    'fixtures' => function (object $f): void {
        $key = fn (int $team, string $uuid, array $more = []) => PrivateKey::forceCreate($more + ['uuid' => $uuid, 'name' => $uuid, 'team_id' => $team, 'private_key' => RSA::createKey(2048)->toString('PKCS1')])->id;
        $f->key = $key($f->team->id, 'store-deploy-key');
        $key($f->other->team->id, 'other-deploy-key');
        $host = $key($f->team->id, 'store-host-key');
        Server::factory()->create(['uuid' => 'store-host', 'team_id' => $f->team->id, 'name' => 'host', 'ip' => 'host.docker.internal', 'private_key_id' => $host]);
        $github = ['api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'app_id' => 11, 'installation_id' => 22, 'client_id' => 'c', 'client_secret' => 's', 'webhook_secret' => 'w', 'is_public' => false];
        GithubApp::forceCreate(['id' => 0, 'uuid' => 'public-github', 'name' => 'Public GitHub', 'team_id' => 0, 'is_public' => true, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com']);
        GithubApp::forceCreate($github + ['uuid' => 'store-github', 'name' => 'store', 'team_id' => $f->team->id, 'private_key_id' => $f->key]);
        GithubApp::forceCreate($github + ['uuid' => 'other-github', 'name' => 'other', 'team_id' => $f->other->team->id, 'private_key_id' => $f->key]);
        $gitea = ['api_url' => 'https://gitea.example.com/api/v1', 'html_url' => 'https://gitea.example.com', 'team_id' => $f->team->id, 'webhook_secret' => 'w'];
        GiteaApp::forceCreate($gitea + ['uuid' => 'store-gitea', 'name' => 'gitea', 'access_token' => 'a', 'refresh_token' => 'r', 'expires_at' => 2000000000, 'organization' => 'Acme, tools']);
        GiteaApp::forceCreate($gitea + ['uuid' => 'store-unconnected', 'name' => 'unconnected']);
        Application::factory()->create($f->location + ['uuid' => 'store-compose', 'name' => 'compose app', 'build_pack' => 'dockercompose', 'docker_compose_domains' => '{"web":{"domain":"https://compose.example.com:3000"}}', 'docker_compose_raw' => "services:\n  web:\n    image: nginx\n"]);
        Application::factory()->create(['environment_id' => $f->elsewhere->environments()->sole()->id] + $f->location + ['uuid' => 'store-hidden', 'name' => 'hidden', 'fqdn' => 'https://hidden.example.com']);
        ServiceApplication::forceCreate(['uuid' => 'store-part', 'name' => 'web', 'service_id' => $f->service->id, 'fqdn' => 'https://part.example.com', 'image' => 'nginx']);
    },
    'run' => function (object $f, Calls $call): void {
        $call->random(['manual_webhook_secret_github', 'manual_webhook_secret_gitlab', 'manual_webhook_secret_bitbucket', 'manual_webhook_secret_gitea']);
        $call->watchCache("team:{$f->team->id}:has-weak-private-keys");
        $place = ['project_uuid' => $f->project->uuid, 'server_uuid' => $f->server->uuid, 'environment_name' => $f->environment->name];
        $base = $place + ['git_branch' => 'main', 'build_pack' => 'nixpacks', 'ports_exposes' => '3000', 'name' => 'web', 'autogenerate_domain' => false];
        $public = '/api/v1/applications/public';
        $deployKey = '/api/v1/applications/private-deploy-key';
        $repository = ['git_repository' => 'https://git.example.com/acme/shop.git'] + $base;
        $ssh = ['git_repository' => 'git@git.example.com:acme/shop.git', 'private_key_uuid' => 'store-deploy-key'] + $base;

        foreach (['anonymous' => 401, 'read' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
            $call('POST', $public, $repository, $status, $role);
            $call('POST', $deployKey, $ssh, $status, $role);
        }
        $call('POST', $public, $repository, 201, 'granted');
        $call('POST', $deployKey, $ssh, 403, 'granted');
        $call('POST', $deployKey, $ssh, 201, 'write');

        // Repositories
        foreach (['ftp://x', 'acme/shop', 'https://localhost/a/b', 'http://127.0.0.2/a', 'http://[::1]/a', 'https://git.local/a', 'https://git.example.com/a?b', 'https://git.example.com/a b', 'https://git.example.com/a;b', 'https://git.example.com/%0a', 'https://git.example.com/a/../b',
            'https://git%2eexample.com/a', 'git@git.example.com:', 'git@git.example.com:a@b', 'ssh://git.example.com/a', 'git://git.example.com', 'https://', "https://git.example.com/a\nb", null, 5] as $wrong) {
            $call('POST', $public, ['git_repository' => $wrong] + $base, 422);
        }
        foreach (['ssh://git@git.example.com:2222/acme/shop.git', 'git@git.example.com:2222/acme/shop.git', 'git@[2001:db8::1]:acme/shop.git', 'http://10.0.0.1:3000/acme/shop', 'https://git.example.com/a%20b/c.git',
            'https://github.com/acme/shop.git', 'git@github.com:acme/shop.git', 'https://github.com/acme', 'https://github.com/acme/shop/tree/main'] as $right) {
            $call('POST', $public, ['git_repository' => $right] + $base, 201);
        }
        // Spatie\Url refuses the scheme.
        $call->mayLog('/applications/public');
        $call('POST', $public, ['git_repository' => 'git://git.example.com/~acme/shop'] + $base, 500);
        $call->mayLog();
        foreach (['a..b', 'a//b', '/a', 'a.', 'a b', 'ä', 'HEAD', 'a.lock', 'a~1', '', null] as $branch) {
            $call('POST', $public, ['git_branch' => $branch] + $repository, 422);
        }
        $call('POST', $public, ['git_branch' => 'feature/x_1.2'] + $repository, 201);
        foreach (['x', null] as $pack) {
            $call('POST', $public, ['build_pack' => $pack] + $repository, 422);
        }
        foreach (['static', 'dockerfile', 'railpack'] as $pack) {
            $call('POST', $public, ['build_pack' => $pack, 'is_static' => $pack !== 'dockerfile', 'is_spa' => true, 'ports_exposes' => null] + $repository, 201);
        }

        // HTTPS credentials
        $call('POST', $public, ['git_https_username' => 'me', 'git_https_password' => 'secret'] + $repository, 201);
        $call('POST', $public, ['git_https_password' => 'secret'] + $repository, 201);
        $call('POST', $public, ['git_https_username' => 'me'] + $repository, 422);
        $call('POST', $public, ['git_https_username' => 'a:b', 'git_https_password' => "a\nb"] + $repository, 422);
        $call('POST', $public, ['git_https_password' => 'secret', 'git_repository' => 'https://github.com/acme/shop'] + $base, 422);
        $call('POST', $deployKey, ['git_https_password' => 'secret'] + $ssh, 422);

        // Deploy keys
        $call('POST', $deployKey, ['private_key_uuid' => null] + $ssh, 422);
        $call('POST', $deployKey, ['private_key_uuid' => 'other-deploy-key'] + $ssh, 404);
        $call('POST', $deployKey, ['private_key_uuid' => 'store-host-key', 'watch_paths' => "src\n/docs/"] + $ssh, 201);
        $call('POST', $deployKey, ['build_pack' => 'dockercompose', 'ports_exposes' => '1'] + $ssh, 201);
        $call('POST', $deployKey, ['git_repository' => 'https://git.example.com/acme/shop'] + $ssh, 201);

        // Docker Compose
        $compose = ['build_pack' => 'dockercompose', 'docker_compose_location' => '/compose.yaml'] + $repository;
        $domains = fn (array ...$items) => ['docker_compose_domains' => $items] + $compose;
        $call('POST', $public, $compose, 201);
        $call('POST', $public, ['is_raw_compose_deployment_enabled' => true, 'docker_compose_raw' => "services:\n  web:\n    image: nginx\n"] + $compose, 201);
        $call('POST', $public, ['domains' => 'https://a.example.com'] + $compose, 422);
        $call('POST', $public, ['replicas' => 2] + $compose, 422);
        $call('POST', $public, $domains(['name' => 'web', 'domain' => 'https://web.example.com:3000/api,http://www.example.com', 'redirect' => 'www'], ['name' => 'api', 'domain' => null], ['name' => 'job', 'domain' => 'https://job.example.com', 'redirect' => null]), 201);
        $call('POST', $public, ['noindex_domains' => ['https://web.example.com', 'https://x.example.com']] + $domains(['name' => 'web', 'domain' => 'https://web.example.com:3000']), 201);
        $call('POST', $public, $domains(['name' => 'web', 'x' => 1], ['domain' => 'https://a.example.com'], ['name' => 1, 'domain' => 5, 'redirect' => 'x']), 422);
        $call('POST', $public, ['docker_compose_domains' => ['x']] + $compose, 422);
        $call('POST', $public, ['docker_compose_domains' => 'x'] + $compose, 422);
        $call('POST', $public, ['docker_compose_domains' => null] + $compose, 201);
        $call('POST', $public, ['docker_compose_domains' => [['name' => 'web', 'domain' => 'https://x.example.com']]] + $repository, 201);
        $twice = $domains(['name' => 'web', 'domain' => 'https://a.example.com,https://b.example.com'], ['name' => 'api', 'domain' => 'https://a.example.com']);
        $call('POST', $public, $twice, 422);
        $call('POST', $deployKey, $twice + $ssh, 422);
        $call('POST', $public, ['force_domain_override' => true] + $twice, 201);
        $taken = $domains(['name' => 'web', 'domain' => 'http://compose.example.com,https://part.example.com'], ['name' => 'api', 'domain' => 'https://hidden.example.com/']);
        $call('POST', $public, $taken, 409);
        $call('POST', $public, $taken, 409, 'granted');
        $call('POST', $public, ['force_domain_override' => true] + $taken, 201);

        // GitHub
        $github = '/api/v1/applications/private-github-app';
        $token = ['match' => '/access_tokens', 'status' => 201, 'body' => ['token' => 'installation-secret', 'expires_at' => '2030-01-01T00:00:00Z']];
        $repo = fn (array $reply = []) => ['match' => '/repos/', ...$reply];
        $answer = fn (array ...$rules) => $call->outside(http: [$token, ['match' => '/zen', 'body' => 'ok', 'headers' => ['Date' => now()->toRfc7231String()]], ...$rules]);
        $private = ['git_repository' => 'acme/shop', 'github_app_uuid' => 'store-github'] + $base;
        foreach (['anonymous' => 401, 'read' => 403, 'member' => 403, 'foreign' => 404, 'granted' => 403] as $role => $status) {
            $call('POST', $github, $private, $status, $role);
        }
        $call('POST', $github, ['github_app_uuid' => null, 'git_repository' => null] + $private, 422);
        $call('POST', $github, ['github_app_uuid' => 'other-github'] + $private, 404);
        $answer($repo(['status' => 404]));
        $call('POST', $github, $private, 404);
        $answer($repo(['status' => 422, 'body' => ['message' => 'No']]));
        $call('POST', $github, $private, 400);
        $answer($repo(['status' => 403, 'headers' => ['X-RateLimit-Remaining' => '0', 'X-RateLimit-Reset' => '1770091600'], 'body' => ['message' => 'API rate limit exceeded']]));
        $call('POST', $github, $private, 429);
        $answer($repo(['body' => ['id' => 90, 'full_name' => 'acme/shop']]));
        $call('POST', $github, $private, 201);
        $call('POST', $github, ['git_repository' => 'https://github.com/acme/shop.git', 'watch_paths' => 'src/**'] + $private, 201);
        $call('POST', $github, ['docker_compose_domains' => $twice['docker_compose_domains'], 'build_pack' => 'dockercompose'] + $private, 422);
        $call('POST', $github, ['docker_compose_domains' => [['name' => 'web', 'domain' => 'https://gh.example.com']], 'build_pack' => 'dockercompose'] + $private, 201);

        // Gitea
        $gitea = '/api/v1/applications/private-gitea-app';
        $private = ['git_repository' => 'acme/shop', 'gitea_app_uuid' => 'store-gitea'] + $base;
        foreach (['anonymous' => 401, 'read' => 403, 'member' => 403, 'foreign' => 404, 'granted' => 403] as $role => $status) {
            $call('POST', $gitea, $private, $status, $role);
        }
        $call('POST', $gitea, ['gitea_app_uuid' => 'missing'] + $private, 404);
        $call('POST', $gitea, ['gitea_app_uuid' => 'store-unconnected'] + $private, 404);
        $call('POST', $gitea, ['git_repository' => 'https://other.example.com/acme/shop'] + $private, 422);
        $call('POST', $gitea, ['git_repository' => 'shop'] + $private, 422);
        foreach ([[404, []], [500, ['message' => 'No']], [200, ['id' => 7, 'owner' => ['login' => 'else']]], [200, ['id' => 'x', 'owner' => ['login' => 'acme']]]] as [$status, $body]) {
            $call->outside(http: [$repo(compact('status', 'body'))]);
            $call('POST', $gitea, $private, $status === 500 || ($body['id'] ?? null) === 'x' ? 400 : 404);
        }
        $call->outside(http: [$repo(['body' => ['id' => 7, 'owner' => ['login' => 'acme']]])]);
        $call('POST', $gitea, $private, 201);
        $call('POST', $gitea, ['git_repository' => 'https://gitea.example.com/acme/shop.git', 'instant_deploy' => true] + $private, 201);

        // Generated names and domains
        $call->random(['name'], false);
        $call->random(['config_hash', 'custom_labels']);
        foreach (['https://git.example.com/acme/My Shop.git' => 422, 'https://git.example.com/acme/MyShop.git' => 201] as $url => $status) {
            $call('POST', $public, array_diff_key(['git_repository' => $url, 'git_branch' => 'Feature/A_b'] + $repository, ['name' => 1, 'autogenerate_domain' => 1]), $status);
        }
        $call('POST', $deployKey, array_diff_key(['instant_deploy' => true] + $ssh, ['name' => 1, 'autogenerate_domain' => 1]), 201);
        $call('POST', $public, array_diff_key(['instant_deploy' => true] + $compose, ['name' => 1, 'autogenerate_domain' => 1]), 201);
    },
];
