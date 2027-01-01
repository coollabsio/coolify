<?php

use App\Models\EnvironmentConfigLink;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\PrivateKey;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Calls;

$file = fn (array $resources, array $more = []): string => json_encode($more + ['version' => 1, 'resources' => (object) $resources, 'environments' => ['production' => ['branch' => 'main'], 'staging' => ['branch' => 'staging']]], JSON_UNESCAPED_SLASHES);
$answer = fn (?string $file, string $commit = 'a'): array => ['match' => 'ls-tree HEAD', 'stdout' => str_repeat($commit, 40)."\n".($file === null ? '__COOLIFY_CONFIG_MISSING__' : base64_encode($file))."\n"];
$app = ['type' => 'application', 'build' => ['pack' => 'nixpacks'], 'ports' => ['exposes' => '3000'], 'env' => ['TOKEN' => ['required' => true], 'PLAIN' => ['value' => 'x']]];

return [
    'fixtures' => function (object $f): void {
        $f->link = fn (string $uuid, string $environment, array $attributes): EnvironmentConfigLink => EnvironmentConfigLink::forceCreate($attributes + [
            'uuid' => $uuid, 'environment_id' => $f->project->environments()->create(['name' => $environment])->id, 'mode' => 'git', 'repository' => 'https://git.example.com/acme/shop.git', 'branch' => 'main',
            'file_path' => 'coolify.json', 'webhook_secret' => 'secret', 'read_server_id' => $f->server->id, 'destination_type' => $f->destination->getMorphClass(), 'destination_id' => $f->destination->id, 'auto_apply' => true,
        ]);
        ($f->link)('store-git', 'git', []);
        ($f->link)('store-slow', 'slow', ['auto_apply' => false, 'suspended_at' => now(), 'file_path' => '/deploy/it.json']);
        ($f->link)('store-nowhere', 'nowhere', ['read_server_id' => null]);
        ($f->link)('store-api', 'api', ['mode' => 'api', 'repository' => null]);
        ($f->link)('store-paused', 'paused', ['mode' => 'api', 'repository' => null, 'suspended_at' => now()]);
        ($f->link)('store-manual', 'manual', ['mode' => 'api', 'repository' => null, 'auto_apply' => false]);
        unset($f->link);
        DB::table('environments')->where('id', $f->environment->id)->update(['uuid' => 'store-environment']);
        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $pem);
        $key = PrivateKey::factory()->create(['uuid' => 'store-key', 'name' => 'deploy', 'team_id' => $f->team->id, 'private_key' => $pem]);
        GitlabApp::forceCreate(['uuid' => 'store-gitlab', 'name' => 'lab', 'team_id' => $f->team->id, 'is_public' => false, 'access_token' => 'access/token', 'refresh_token' => 'refresh', 'client_id' => 'client', 'client_secret' => 'secret',
            'expires_at' => now()->addYear()->getTimestamp(), 'api_url' => 'https://gitlab.example.com/api/v4', 'html_url' => 'https://gitlab.example.com']);
        GithubApp::forceCreate(['uuid' => 'store-hub', 'name' => 'hub', 'team_id' => $f->team->id, 'is_public' => true, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com']);
        $f->application->forceFill(['config_key' => 'taken'])->saveQuietly();
    },

    'run' => function (object $f, Calls $call) use ($file, $answer, $app): void {
        // Apply a file in API mode
        $apply = fn (string $uuid): string => "/api/v1/config/links/$uuid/apply";
        $safe = $file(['cache' => ['type' => 'redis']], ['environments' => ['api' => ['branch' => 'api'], 'manual' => ['branch' => 'manual'], 'paused' => ['branch' => 'paused']]]);
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'foreign' => 404] as $role => $status) {
            $call('POST', $apply('store-api'), ['file' => $safe], $status, $role);
        }
        $call('POST', $apply('missing'), ['file' => $safe], 404);
        foreach ([null, [], ['file' => null], ['file' => 5]] as $body) {
            $call('POST', $apply('store-api'), $body, 422);
        }
        $call('POST', $apply('store-paused'), null, 409);
        $call('POST', $apply('store-api'), ['file' => '{'], 422);
        $call('POST', $apply('store-api'), ['file' => $file(['cache' => ['type' => 'redis', 'server' => 'gone']], ['environments' => ['api' => ['branch' => 'api']]])], 422);
        $call('POST', $apply('store-api'), ['file' => $safe], 202);
        $call('POST', $apply('store-manual'), ['file' => $safe]);

        // Read the file of the branch
        $call('POST', $apply('store-git'), ['file' => 'x'], 422);
        $call->outside([$answer($file(['cache' => ['type' => 'redis']]))]);
        $call('POST', $apply('store-git'), null, 202);
        $call->outside([$answer($file(['cache' => ['type' => 'redis']]), 'b')]);
        $call('POST', $apply('store-slow'), null, 202);
        $call->outside([$answer(null)]);
        $call('POST', $apply('store-git'), null, 422);
        $call->outside([['match' => 'ls-tree HEAD', 'stderr' => "fatal: unable to access 'https://x:secret-token@git.example.com/acme/shop.git/'", 'exit_code' => 1]]);
        $call('POST', $apply('store-git'), null, 422);
        $call->outside();
        $call('POST', $apply('store-git'), null, 422);
        $call('POST', $apply('store-nowhere'), null, 422);

        // Plan a template
        $path = '/api/v1/environments/store-environment/config/template/plan';
        $body = ['repository' => 'https://git.example.com/acme/shop.git', 'branch' => 'staging', 'source_type' => 'public', 'server_uuid' => 'store-server'];
        foreach (['anonymous' => 401, 'read' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'foreign' => 404] as $role => $status) {
            $call('POST', $path, $body, $status, $role);
        }
        $call('POST', '/api/v1/environments/missing/config/template/plan', $body, 404);
        foreach ([[], ['branch' => 'a..b'] + $body, ['source_type' => 'deploy_key'] + $body, ['source_type' => 'x'] + $body, ['source_type' => 'deploy_key', 'source_uuid' => 'missing'] + $body, ['file_path' => '../x'] + $body,
            ['server_uuid' => 'other-server'] + $body, ['server_uuid' => 5] + $body, ['repository' => 'http://a b'] + $body, ['destination_uuid' => 'missing'] + $body] as $wrong) {
            $call('POST', $path, $wrong, 422);
        }
        $template = $file(['web' => $app, 'image' => ['type' => 'application', 'build' => ['pack' => 'dockerimage'], 'image' => ['name' => 'nginx']], 'fork' => ['source' => ['repository' => 'acme/fork', 'branch' => 'x']] + $app, 'cache' => ['type' => 'redis']],
            ['moved' => [['from' => 'a', 'to' => 'b']], 'unmanage' => ['c']]);
        foreach (['public' => null, 'gitlab_app' => 'store-gitlab', 'github_app' => 'store-hub'] as $kind => $uuid) {
            $call->outside([$answer($template)]);
            $call('POST', $path, ['source_type' => $kind, 'source_uuid' => $uuid, 'destination_uuid' => 'store-destination'] + $body, 200, 'root');
        }
        $call('POST', $path, $body, 200, 'write');
        $call->outside([$answer($file(['taken' => ['type' => 'redis']]))]);
        $call('POST', $path, $body);
        $call->outside([$answer('{"version":2}')]);
        $call('POST', $path, $body, 422);
        $call->outside([$answer(null)]);
        $call('POST', $path, ['file_path' => 'app/coolify.json'] + $body, 422);
        $call->outside([['match' => 'ls-tree HEAD', 'stderr' => 'coolify.json is a symbolic link. Use a regular file.', 'exit_code' => 1]]);
        $call('POST', $path, $body, 422);
        $call->outside([['match' => 'ls-tree HEAD', 'stdout' => str_repeat('a', 40)."\n__COOLIFY_CONFIG_TOO_LARGE__\n"]]);
        $call('POST', $path, $body, 422);
        // The SSH configuration has the random ID of the checkout in base64. LaravelGoLiveJobs/conf_config.php compares its text.
        $call->random(['stdin']);
        $call->outside([$answer($template)]);
        $call('POST', $path, ['repository' => 'git@git.example.com:acme/shop.git', 'source_type' => 'deploy_key', 'source_uuid' => 'store-key'] + $body);
        EnvironmentConfigLink::query()->where('uuid', 'store-api')->update(['environment_id' => $f->environment->id]);
        $call('POST', $path, $body, 422);
    },
];
