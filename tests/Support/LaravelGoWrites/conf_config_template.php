<?php

use App\Models\DnsProviderZone;
use App\Models\EnvironmentConfigLink;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\IntegrationToken;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\Server;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Calls;

$text = fn (array $resources, array $more = []): string => json_encode($more + ['version' => 1, 'resources' => (object) $resources, 'environments' => ['production' => ['branch' => 'main']]], JSON_UNESCAPED_SLASHES);
$answer = fn (?string $file, string $commit = 'a'): array => ['match' => 'ls-tree HEAD', 'stdout' => str_repeat($commit, 40)."\n".($file === null ? '__COOLIFY_CONFIG_MISSING__' : base64_encode($file))."\n"];
$app = ['type' => 'application', 'build' => ['pack' => 'dockerfile'], 'ports' => ['exposes' => '3000']];
$compose = "services:\n  web:\n    image: 'nginx:alpine'\n    environment:\n      - SERVICE_URL_WEB_80\n      - 'MODE=\${MODE:-production-mode}'\n    volumes:\n      - 'site:/data'\n";

/*
 * Creates resources from a coolify.json one time. LaravelGoLiveJobs/conf_apply.php compares the writes of each resource type.
 */
return [
    'fixtures' => function (object $f): void {
        DB::table('environments')->where('id', $f->environment->id)->update(['uuid' => 'store-environment']);
        $linked = $f->project->environments()->create(['name' => 'linked']);
        $linked->forceFill(['uuid' => 'store-linked'])->save();
        EnvironmentConfigLink::forceCreate(['uuid' => 'store-link', 'environment_id' => $linked->id, 'mode' => 'api', 'branch' => 'main', 'file_path' => 'coolify.json', 'webhook_secret' => 'secret', 'auto_apply' => true]);
        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $pem);
        PrivateKey::factory()->create(['uuid' => 'store-key', 'name' => 'deploy', 'team_id' => $f->team->id, 'private_key' => $pem]);
        GitlabApp::forceCreate(['uuid' => 'store-gitlab', 'name' => 'lab', 'team_id' => $f->team->id, 'is_public' => false, 'access_token' => 'lab-token', 'refresh_token' => 'refresh', 'client_id' => 'client', 'client_secret' => 'secret',
            'expires_at' => now()->addYears(5)->getTimestamp(), 'api_url' => 'https://gitlab.example.com/api/v4', 'html_url' => 'https://gitlab.example.com']);
        GithubApp::forceCreate(['uuid' => 'store-hub', 'name' => 'hub', 'team_id' => $f->team->id, 'is_public' => true, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com']);
        Server::factory()->create(['uuid' => 'store-second', 'team_id' => $f->team->id, 'name' => 'second', 'ip' => '10.0.0.9', 'private_key_id' => $f->server->private_key_id]);
        S3Storage::forceCreate(['uuid' => 'store-bucket', 'name' => 'bucket', 'region' => 'us-east-1', 'key' => 'key', 'secret' => 'secret', 'bucket' => 'bucket', 'endpoint' => 'https://s3.example.com', 'team_id' => $f->team->id, 'is_usable' => true]);
        $dns = IntegrationToken::forceCreate(['uuid' => 'store-dns', 'team_id' => $f->team->id, 'provider' => 'cloudflare', 'name' => 'DNS', 'token' => 'dns-secret', 'capabilities' => ['dns'], 'metadata' => ['automatic_dns' => true]]);
        DnsProviderZone::forceCreate(['id' => 1, 'uuid' => 'store-zone', 'integration_token_id' => $dns->id, 'provider_zone_id' => 'cf-zone', 'name' => 'example.com']);
    },

    'run' => function (object $f, Calls $call) use ($text, $answer, $app, $compose): void {
        $path = '/api/v1/environments/store-environment/config/template';
        $body = ['repository' => 'https://git.example.com/acme/shop.git', 'branch' => 'main', 'source_type' => 'public', 'server_uuid' => 'store-server'];
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'scopedElsewhere' => 403, 'foreign' => 404] as $role => $status) {
            $call('POST', $path, $body, $status, $role);
        }
        $call('POST', '/api/v1/environments/missing/config/template', $body, 404);
        foreach ([[], ['repository' => str_repeat('a', 501)] + $body, ['repository' => 'http://a b'] + $body, ['branch' => 'a..b'] + $body, ['file_path' => '../x'] + $body, ['source_type' => 'x'] + $body, ['source_type' => 'deploy_key'] + $body,
            ['source_type' => 'deploy_key', 'source_uuid' => 'missing'] + $body, ['server_uuid' => 'other-server'] + $body, ['server_uuid' => 5] + $body, ['destination_uuid' => 'missing'] + $body, ['destination_uuid' => 'other-destination'] + $body,
            ['commit' => 'main'] + $body, ['commit' => str_repeat('A', 40)] + $body, ['commit' => str_repeat('a', 40)."\n"] + $body, ['commit' => 5] + $body] as $wrong) {
            $call('POST', $path, $wrong, 422);
        }

        // The file cannot be read, or has errors
        foreach ([null, '{"version":2}', '{', $text(['a' => ['type' => 'redis', 'server' => 'gone']]), $text(['a' => ['type' => 'redis'], 'b' => ['type' => 'application']])] as $file) {
            $call->outside([$answer($file)]);
            $call('POST', $path, $body, 422);
        }
        $call->outside([['match' => 'ls-tree HEAD', 'stderr' => "fatal: unable to access 'https://x:secret-token@git.example.com/acme/shop.git/'", 'exit_code' => 1]]);
        $call('POST', $path, $body, 422);
        $call->outside([$answer($text(['fork' => ['source' => ['repository' => 'acme/fork', 'branch' => 'x', 'gitlab_app' => 'lab']] + $app, 'cache' => ['type' => 'redis']]))], [['match' => 'https://gitlab.example.com/', 'status' => 404, 'body' => ['message' => '404 Project Not Found']]]);
        $call('POST', $path, $body, 422);
        $call->outside([$answer($text(['cache' => ['type' => 'redis']]))]);
        $call('POST', '/api/v1/environments/store-linked/config/template', $body, 422);

        // Create
        $call->random(['manual_webhook_secret_github', 'manual_webhook_secret_gitlab', 'manual_webhook_secret_bitbucket', 'manual_webhook_secret_gitea', 'postgres_password', 'value']);
        $call('POST', $path, ['commit' => null] + $body, 201, 'write');
        $call('POST', $path, ['commit' => str_repeat('b', 40)] + $body, 201);
        // A new service has a random name before it gets the name of the file.
        $call->random(['name'], sameLength: false);
        $call->outside([$answer($text([
            'db' => ['type' => 'postgresql', 'backups' => [['frequency' => 'daily', 'databases' => 'app', 's3_storage' => 'bucket', 'save_s3' => true]], 'tags' => ['data']],
            'web' => ['domains' => ['https://web.example.com'], 'storages' => ['data' => ['mount' => '/data']], 'files' => ['/etc/app.conf' => ['content' => "a=1\n"]], 'scheduled_tasks' => ['clean' => ['command' => 'clean', 'frequency' => 'daily']],
                'env' => ['TOKEN' => ['required' => true], 'PLAIN' => ['value' => 'a-plain-value'], 'KEY' => ['generate' => 'password'], 'DATABASE_URL' => ['ref' => 'resource.db.internal_url']]] + $app,
            'stack' => ['type' => 'service', 'compose' => $compose, 'services' => ['web' => ['domains' => ['https://stack.example.com']]], 'env' => ['MODE' => ['value' => 'staging-mode']]],
            'kuma' => ['type' => 'service', 'template' => 'uptime-kuma'],
        ]))]);
        $call('POST', $path, $body, 201);
        // The names of the resources are not unique, so the same file creates them again without their domains.
        $call->outside([$answer($text(['db' => ['type' => 'postgresql'], 'web' => $app]))]);
        $call('POST', $path, ['server_uuid' => 'store-second'] + $body, 201);
        $call('POST', $path, ['destination_uuid' => 'store-destination'] + $body, 201);
        $call->outside([$answer($text(['web' => $app]))]);
        $call('POST', $path, ['source_type' => 'github_app', 'source_uuid' => 'store-hub', 'repository' => 'acme/shop'] + $body, 422);
        $call->outside([$answer($text(['web' => $app]))], [['match' => 'https://gitlab.example.com/', 'body' => ['id' => 5, 'path_with_namespace' => 'acme/shop']]]);
        $call('POST', $path, ['source_type' => 'gitlab_app', 'source_uuid' => 'store-gitlab', 'repository' => 'acme/shop'] + $body, 201);
        // The SSH configuration has the random ID of the checkout in base64. LaravelGoLiveJobs/conf_config.php compares its text.
        $call->random(['stdin']);
        $call('POST', $path, ['source_type' => 'deploy_key', 'source_uuid' => 'store-key', 'repository' => 'git@git.example.com:acme/shop.git'] + $body, 201);
        // The domains are in use now
        $call->outside([$answer($text(['web' => ['domains' => ['https://web.example.com']] + $app]))]);
        $call('POST', $path, $body, 422);
    },
];
