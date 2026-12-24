<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\DnsProviderZone;
use App\Models\GithubApp;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use App\Models\PrivateKey;
use Tests\Support\LaravelGoWrites\Support\Calls;

/*
 * Open, redeploy, approve and delete the preview of a pull request.
 */

return [
    'fixtures' => function (object $f): void {
        $f->github = GithubApp::forceCreate(['uuid' => 'store-github', 'name' => 'github', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'team_id' => $f->team->id, 'is_public' => false, 'deployments' => 'write']);
        $f->server->update(['user' => 'deployer', 'private_key_id' => PrivateKey::factory()->create(['uuid' => 'store-key', 'team_id' => $f->team->id])->id]);
        $f->application->update(['fqdn' => 'https://app.example.com:3000,http://www.example.com/path']);
        $make = fn (string $name, array $attributes) => Application::factory()->create($attributes + $f->location + ['uuid' => "store-$name", 'name' => $name]);
        $f->image = $make('image', ['build_pack' => 'dockerimage', 'docker_registry_image_name' => 'nginx', 'docker_registry_image_tag' => 'latest', 'fqdn' => 'https://image.example.com']);
        $f->dockerfile = $make('dockerfile', ['build_pack' => 'dockerfile', 'dockerfile' => 'FROM scratch']);
        $f->compose = $make('compose', ['build_pack' => 'dockercompose', 'fqdn' => null, 'compose_parsing_version' => '5',
            'docker_compose_raw' => "services:\n  web:\n    image: nginx\n    ports: ['80']\n  db:\n    image: postgres:16\n",
            'docker_compose_domains' => json_encode(['web' => ['domain' => 'https://compose.example.com:8080', 'redirect' => 'www']])]);
    },
    'run' => function (object $f, Calls $call): void {
        $app = $f->application->refresh();
        $path = "/api/v1/applications/$app->uuid/previews";
        $idle = fn () => ApplicationDeploymentQueue::query()->delete();
        $new = ['pull_request_id' => 7, 'git_type' => 'github', 'pull_request_html_url' => 'https://github.com/a/b/pull/7'];

        // Access
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404, 'deploy' => 403] as $role => $status) {
            $call('POST', $path, $new, $status, $role);
        }
        $call('POST', '/api/v1/applications/missing/previews', $new, 404);
        $call('POST', '/api/v1/applications/store-dockerfile/previews', $new, 400);

        // Validation
        foreach ([null, '[1', ['pull_request_id' => 0], ['pull_request_id' => 2147483648], ['pull_request_id' => 'x'], ['pull_request_id' => 3],
            ['git_type' => 'svn'] + $new, ['git_type' => 'bitbucket'] + $new, ['git_type' => null] + $new, ['docker_tag' => 'x'] + $new, ['docker_tag' => null] + $new, ['commit' => 'zz'] + $new,
            ['commit' => 'abc'] + $new, ['pull_request_html_url' => 'nope'] + $new, ['force' => 'maybe', 'instant_deploy' => 3] + $new] as $body) {
            $call('POST', $path, $body, 422);
        }
        foreach ([$new, ['pull_request_id' => 1], ['pull_request_id' => 1, 'docker_tag' => 'a b'], ['pull_request_id' => 1, 'docker_tag' => 'x', 'commit' => 'abcdef0'], ['pull_request_id' => 1, 'docker_tag' => ' ']] as $body) {
            $call('POST', '/api/v1/applications/store-image/previews', $body, 422);
        }

        // Open and redeploy
        $call('POST', $path, ['instant_deploy' => false] + $new, 201);
        $call('POST', $path, $new, 200, 'deploy');
        $call('POST', $path, $new, 200, 'deploy');
        $call('POST', $path, ['force' => true, 'pull_request_id' => '7'], 200, 'deploy');
        $call('POST', $path, ['commit' => 'ABCDEF0'] + $new, 403, 'deploy');
        $call('POST', $path, ['git_type' => 'gitlab'] + $new, 403, 'deploy');
        $call('POST', $path, ['pull_request_html_url' => 'https://github.com/a/b/pull/8', 'commit' => 'ABCDEF0'] + $new);
        $call('POST', $path, ['git_type' => 'gitea', 'instant_deploy' => false, 'pull_request_id' => 7]);
        $idle();
        foreach (['root' => 11, 'granted' => 12, 'scoped' => 13, 'scopedResource' => 14] as $role => $id) {
            $call('POST', $path, ['pull_request_id' => $id] + $new, 201, $role);
            $idle();
        }
        $call('POST', $path, ['pull_request_id' => 15, 'git_type' => 'bitbucket', 'commit' => str_repeat('A', 40)], 201);
        $app->forceFill(['source_id' => $f->github->id, 'source_type' => GithubApp::class])->saveQuietly();
        $call('POST', $path, ['pull_request_id' => 16], 201);
        $f->server->settings->update(['deployment_queue_limit' => 0]);
        $call('POST', $path, ['pull_request_id' => 17], 429);
        $f->server->settings->update(['deployment_queue_limit' => 25]);
        $idle();
        $image = '/api/v1/applications/store-image/previews';
        $call('POST', $image, ['pull_request_id' => 1, 'docker_tag' => 'pr-1'], 201);
        $call('POST', $image, ['pull_request_id' => 1]);
        $call('POST', $image, ['pull_request_id' => 1, 'docker_tag' => ' pr-2 ']);
        $call('POST', $image, ['pull_request_id' => 1, 'docker_tag' => 'pr-2']);
        $call('POST', $image, ['pull_request_id' => 1, 'docker_tag' => 'pr-3'], 403, 'deploy');
        $call('POST', '/api/v1/applications/store-compose/previews', $new, 201);
        $idle();

        // Approve the commit of a fork
        $commit = str_repeat('a', 40);
        $approve = "$path/21/approve";
        $fork = ApplicationPreview::forceCreate(['application_id' => $app->id, 'pull_request_id' => 21, 'pull_request_html_url' => 'https://github.com/a/b/pull/21', 'git_type' => 'github', 'is_fork_pull_request' => true, 'pending_approval_commit' => $commit]);
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
            $call('POST', $approve, ['commit' => $commit], $status, $role);
        }
        foreach (['0', '-1', 'x', '2147483648', '99999999999999999999'] as $id) {
            $call('POST', "$path/$id/approve", ['commit' => $commit], 422);
        }
        $call('POST', "$path/99/approve", ['commit' => $commit], 404);
        foreach ([null, ['commit' => 5], ['commit' => 'abc'], ['commit' => str_repeat('a', 41)]] as $body) {
            $call('POST', $approve, $body, 422);
        }
        $call('POST', $approve, ['commit' => str_repeat('b', 40)], 409);
        $f->server->settings->update(['deployment_queue_limit' => 0]);
        $call('POST', $approve, ['commit' => strtoupper($commit)], 429, 'granted');
        $f->server->settings->update(['deployment_queue_limit' => 25]);
        $call('POST', $approve, ['commit' => $commit], 200, 'scoped');
        $call('POST', $approve, ['commit' => $commit]);
        $call('POST', $approve, ['commit' => str_repeat('b', 40)], 409);
        $fork->forceFill(['pending_approval_commit' => str_repeat('c', 64)])->save();
        $call('POST', $approve, ['commit' => $commit], 409);
        $call('POST', "$path/021/approve", ['commit' => str_repeat('c', 64)]);

        // Delete
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
            $call('DELETE', "$path/7", null, $status, $role);
        }
        $call('DELETE', "$path/x", null, 422);
        $call('DELETE', "$path/99", null, 404);
        $token = IntegrationToken::forceCreate(['uuid' => 'store-cloudflare', 'team_id' => $f->team->id, 'provider' => 'cloudflare', 'name' => 'Cloudflare', 'token' => 'store-secret', 'capabilities' => ['dns']]);
        $zone = DnsProviderZone::forceCreate(['uuid' => 'store-zone', 'integration_token_id' => $token->id, 'provider_zone_id' => 'cf-zone', 'name' => 'example.com']);
        ManagedDnsRecord::forceCreate(['uuid' => 'store-record', 'team_id' => $f->team->id, 'integration_token_id' => $token->id, 'dns_provider_zone_id' => $zone->id, 'provider_record_id' => 'r', 'type' => 'A', 'name' => 'pr.example.com', 'content' => '192.0.2.1', 'owned' => true])->addReference($fork);
        $container = json_encode(['ID' => 'a', 'Names' => 'web-pr', 'Labels' => 'coolify.pullRequestId=21', 'State' => 'running']);
        $call->outside([['match' => '--filter name=', 'stdout' => 'dep'], ['match' => 'docker ps', 'stdout' => $container]]);
        $call('DELETE', "$path/21");
        $call('DELETE', "$path/21", null, 404);
        $call('DELETE', "$path/7", null, 200, 'granted');
        $call('DELETE', "$path/11", null, 200, 'scoped');
        $call('DELETE', "$path/12", ['uuid' => 'store-image'], 404);
        $call('DELETE', "$path/1", ['uuid' => 'store-image']);
        $f->server->settings->update(['is_usable' => false]);
        $call('DELETE', "$path/13");
        $f->server->settings->update(['is_usable' => true]);
        $app->update(['source_id' => null, 'source_type' => null]);
        $call('DELETE', "$path/14");
    },
];
