<?php

use App\Models\GithubApp;
use App\Models\PrivateKey;
use phpseclib3\Crypt\RSA;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Mcp;

/*
 * The MCP tools that read repositories and branches from GitHub.
 */
return [
    'fixtures' => function (object $f): void {
        Mcp::fixtures($f);
        [$key, $rootKey] = array_map(fn (int $team): int => PrivateKey::forceCreate(['uuid' => "app-key-$team", 'name' => 'app key', 'team_id' => $team, 'private_key' => RSA::createKey(2048)->toString('PKCS1')])->id, [$f->team->id, 0]);
        $app = fn (string $uuid, int $team, array $more = []) => GithubApp::forceCreate($more + ['uuid' => $uuid, 'name' => $uuid, 'team_id' => $team, 'private_key_id' => $key, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com',
            'app_id' => 11, 'installation_id' => 22, 'client_id' => 'client', 'client_secret' => 'client-secret', 'webhook_secret' => 'hook-secret', 'is_public' => false]);
        $app('store-github', $f->team->id);
        $app('store-incomplete', $f->team->id, ['installation_id' => null]);
        $app('store-public', $f->team->id, ['is_public' => true, 'app_id' => null, 'installation_id' => null, 'private_key_id' => null]);
        $app('shared-github', 0, ['is_system_wide' => true, 'private_key_id' => $rootKey]);
        $app('other-github', $f->other->team->id);
    },
    'run' => function (object $f, Calls $call): void {
        $mcp = new Mcp($call);
        // A refusal of GitHub also compares its clock with the clock of Coolify.
        $denied = ['match' => '/access_tokens', 'status' => 401, 'headers' => ['Date' => 'Tue, 03 Feb 2026 04:00:00 GMT'], 'body' => ['message' => 'Bad']];
        $token = ['match' => '/access_tokens', 'status' => 201, 'body' => ['token' => 'installation-secret']];
        $app = ['github_app_uuid' => 'store-github'];
        $branches = $app + ['owner' => 'acme', 'repo' => 'my.app'];

        // Refused
        foreach (['list_github_repositories', 'list_github_branches'] as $tool) {
            $mcp->error($tool, $branches, 'Missing required permissions: read', 'deploy');
            $mcp->error($tool, [], 'github_app_uuid argument is required.');
            foreach (['missing', 'other-github'] as $uuid) {
                $mcp->error($tool, ['github_app_uuid' => $uuid] + $branches, 'not found');
            }
            $mcp->error($tool, $branches, 'not found', 'foreign');
            $mcp->error($tool, $branches, 'team credentials', 'memberReader');
            foreach (['granted', 'scoped', 'server'] as $role) {
                $mcp->rpc('tools/call', ['name' => $tool, 'arguments' => $branches], 400, $role);
            }
            $mcp->error($tool, ['github_app_uuid' => 'store-incomplete'] + $branches, 'missing');
        }
        $mcp->error('list_github_repositories', ['github_app_uuid' => 'store-public'], 'public');
        $mcp->error('list_github_branches', $app, 'owner argument is required.');
        $mcp->error('list_github_branches', $app + ['owner' => 'acme'], 'repo argument is required.');
        $mcp->error('list_github_branches', ['owner' => 'a/b'] + $branches, 'owner must be');
        $mcp->error('list_github_branches', ['repo' => 'a b'] + $branches, 'repo must be');

        // Repositories
        $page = fn (int $from): array => array_map(fn (int $id): array => ['id' => $id, 'name' => "r$id", 'full_name' => "acme/r$id", 'private' => $id % 2 === 0, 'html_url' => "https://github.com/acme/r$id", 'default_branch' => 'main', 'secret' => 'x'], range($from, $from + 99));
        $call->outside(http: [$token, ['match' => 'page=2', 'body' => ['repositories' => [['id' => 200, 'name' => 'ünicode/"last"']]]], ['match' => '/installation/repositories', 'body' => ['repositories' => $page(1)]]]);
        $mcp->ok('list_github_repositories', $app);
        $mcp->ok('list_github_repositories', ['github_app_uuid' => 'shared-github'], 'read');
        foreach ([401, 403, 404, 500] as $status) {
            $call->outside(http: [$token, ['match' => '/installation/repositories', 'status' => $status, 'body' => ['message' => 'Bad']]]);
            $mcp->error('list_github_repositories', $app, "(HTTP $status)");
        }
        $call->outside(http: [$token, ['match' => '/installation/repositories', 'body' => ['message' => 'nothing']]]);
        $mcp->ok('list_github_repositories', $app);
        $call->outside(http: [$denied]);
        $mcp->error('list_github_repositories', $app, 'Failed to load repositories');

        // Branches
        $list = [['name' => 'main', 'protected' => true, 'commit' => ['sha' => 'abc', 'url' => 'x']], ['name' => 'fix/é']];
        $call->outside(http: [$token, ['match' => '/repos/acme/my.app/branches', 'body' => $list]]);
        $mcp->ok('list_github_branches', $branches);
        foreach (['root', 'memberReader', 'read'] as $role) {
            $mcp->ok('list_github_branches', ['github_app_uuid' => 'store-public'] + $branches, $role);
        }
        foreach ([401, 404, 422] as $status) {
            $call->outside(http: [$token, ['match' => '/branches', 'status' => $status, 'body' => ['message' => 'Bad']]]);
            $mcp->error('list_github_branches', $branches, "(HTTP $status)");
            $mcp->error('list_github_branches', ['github_app_uuid' => 'store-public'] + $branches, "(HTTP $status)");
        }
        $call->outside(http: [$token, ['match' => '/branches', 'status' => 403, 'headers' => ['X-RateLimit-Remaining' => '0', 'X-RateLimit-Reset' => '1770091446'], 'body' => ['message' => 'API rate limit exceeded']]]);
        $mcp->error('list_github_branches', ['github_app_uuid' => 'store-public'] + $branches, 'rate limit');
        $call->outside(http: [$denied]);
        $mcp->error('list_github_branches', $branches, 'Failed to load branches');
    },
];
