<?php

use App\Models\Application;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\PrivateKey;
use Illuminate\Support\Facades\DB;
use phpseclib3\Crypt\RSA;
use Tests\Support\LaravelGoWrites\Support\Calls;

return [
    'fixtures' => function (object $f): void {
        $key = fn (int $team, string $uuid) => PrivateKey::forceCreate(['uuid' => $uuid, 'name' => $uuid, 'team_id' => $team, 'private_key' => RSA::createKey(2048)->toString('PKCS1')])->id;
        $f->key = $key($f->team->id, 'store-app-key');
        $f->lonelyKey = $key($f->team->id, 'store-lonely-key');
        $foreign = $key($f->other->team->id, 'other-app-key');
        $key(0, 'root-app-key');
        $github = fn (string $uuid, int $team, ?int $key, array $more = []) => GithubApp::forceCreate(['uuid' => $uuid, 'name' => $uuid, 'team_id' => $team, 'private_key_id' => $key,
            'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'app_id' => 11, 'installation_id' => 22, 'client_id' => 'client', 'client_secret' => 'client-secret',
            'webhook_secret' => 'hook-secret', 'is_public' => false, ...$more])->id;
        $f->github = $github('store-github', $f->team->id, $f->key);
        $f->shared = $github('store-shared', $f->team->id, $f->key, ['is_system_wide' => true]);
        $f->lonely = $github('store-lonely', $f->team->id, $f->lonelyKey);
        $f->foreignKey = $github('store-foreign-key', $f->team->id, $foreign);
        $f->runner = $github('store-runner', $f->team->id, null);
        $f->otherGithub = $github('other-github', $f->other->team->id, null);
        $f->rootGithub = $github('root-github', 0, null, ['is_system_wide' => true]);
        DB::table('github_runner_configs')->insert(['uuid' => 'store-runner-config', 'server_id' => $f->server->id, 'github_app_id' => $f->runner, 'labels' => '[]', 'is_enabled' => true, 'created_at' => now(), 'updated_at' => now()]);
        $gitlab = fn (string $uuid, int $team, array $more = []) => GitlabApp::forceCreate(['uuid' => $uuid, 'name' => $uuid, 'team_id' => $team, 'api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com',
            'client_id' => 'client', 'client_secret' => 'client-secret', 'webhook_token' => 'hook-token', 'access_token' => 'access', 'app_secret' => 'app-secret', 'is_public' => false, ...$more])->id;
        $f->gitlab = $gitlab('store-gitlab', $f->team->id);
        $f->plainGitlab = $gitlab('store-plain-gitlab', $f->team->id);
        DB::table('gitlab_apps')->where('id', $f->plainGitlab)->update(['webhook_token' => 'plain-token']);
        $f->sharedGitlab = $gitlab('store-shared-gitlab', $f->team->id, ['is_system_wide' => true]);
        $f->otherGitlab = $gitlab('other-gitlab', $f->other->team->id);
        $f->tokens['writeSensitive'] = $f->user->createToken('writeSensitive', ['write', 'read:sensitive'], teamId: $f->team->id)->plainTextToken;
    },
    'run' => function (object $f, Calls $call): void {
        $call->watchCache("team:{$f->team->id}:has-weak-private-keys");
        $denied = ['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'scopedResource' => 403];

        // GitHub
        $path = '/api/v1/github-apps';
        $valid = ['name' => 'New', 'html_url' => 'https://github.com', 'app_id' => 5, 'installation_id' => 6, 'client_id' => 'c', 'client_secret' => 's', 'webhook_secret' => 'w', 'private_key_uuid' => 'store-app-key'];
        foreach ($denied as $role => $status) {
            $call('POST', $path, $valid, $status, $role);
            $call('PATCH', "$path/$f->github", ['name' => 'x'], $status, $role);
        }
        $call('POST', $path, null, 400);
        $call('POST', $path, [], 400);
        $call('POST', $path, ['name' => ' ', 'extra' => 1, 'team_id' => 5], 422);
        $fields = [...array_keys($valid), 'organization', 'api_url', 'custom_user', 'custom_port', 'is_system_wide'];
        foreach ([null, 5, true] as $value) {
            $call('POST', $path, array_fill_keys($fields, $value), 422);
        }
        $call('POST', $path, array_fill_keys(array_diff($fields, ['organization']), ['a' => 1]), 422);
        $call->mayLog('/github-apps');
        $call('POST', $path, [...$valid, 'organization' => ['a']], 500);
        $call->mayLog();
        foreach (['organization' => 'a b', 'name' => str_repeat('ü', 256), 'custom_port' => 65536, 'app_id' => '5.5', 'custom_user' => str_repeat('a', 256), 'api_url' => 'ftp://github.com', 'html_url' => 'http://127.0.0.1/x', 'is_system_wide' => 'yes', 'private_key_uuid' => ''] as $field => $value) {
            $call('POST', $path, [...$valid, $field => $value], 422);
        }
        $call('POST', $path, [...$valid, 'private_key_uuid' => 'other-app-key'], 404);
        $call('POST', $path, [...$valid, 'private_key_uuid' => 'none', 'is_system_wide' => true], 403);
        $call('POST', $path, [...$valid, 'private_key_uuid' => 'root-app-key', 'is_system_wide' => true], 201, 'instance');
        $call('POST', $path, $valid, 201, 'write');
        $call->mayLog('/github-apps');
        $call('POST', $path, [...$valid, 'custom_user' => null], 500);
        $call('POST', $path, [...$valid, 'custom_port' => ''], 500);
        $call->mayLog();
        $call('POST', $path, [...$valid, 'organization' => '/ acme/', 'html_url' => 'https://Acme.GHE.com/x', 'app_id' => ' 12 ', 'is_system_wide' => '0'], 201);
        $call('POST', $path, [...$valid, 'name' => '<b>x</b>', 'organization' => '  ', 'html_url' => 'http://Git.Example.com:8080/a', 'custom_user' => 'me', 'custom_port' => '2222', 'api_url' => ''], 201);
        $call('POST', $path, [...$valid, 'html_url' => 'https://api.example.ghe.com', 'api_url' => 'https://api.example.com/v3/'], 201, 'writeSensitive');

        $call('PATCH', "$path/$f->otherGithub", ['name' => 'x'], 404);
        $call->mayLog('/github-apps');
        $call('PATCH', "$path/abc", ['name' => 'x'], 500);
        $call->mayLog();
        $call('PATCH', "$path/$f->shared", ['name' => 'x'], 403);
        $call('PATCH', "$path/$f->rootGithub", ['name' => 'x'], 200, 'instance');
        $call('PATCH', "$path/$f->github", null);
        $call('PATCH', "$path/$f->github", ['unknown' => 1, 'team_id' => 0, 'is_public' => true]);
        $call('PATCH', "$path/$f->github", array_fill_keys(array_diff($fields, ['organization']), ['a' => 1]), 422);
        $call->mayLog('/github-apps');
        $call('PATCH', "$path/$f->github", ['organization' => ['a']], 500);
        $call->mayLog();
        foreach (['organization' => 'a b', 'custom_port' => 0, 'app_id' => 'x', 'api_url' => 'x', 'html_url' => 'https://localhost', 'is_system_wide' => 'x', 'name' => 5] as $field => $value) {
            $call('PATCH', "$path/$f->github", [$field => $value], 422);
        }
        $call('PATCH', "$path/$f->github", ['is_system_wide' => true], 403);
        $call('PATCH', "$path/$f->github", ['private_key_uuid' => 'other-app-key'], 404);
        $call->mayLog('/github-apps');
        $call('PATCH', "$path/$f->github", ['private_key_uuid' => null, 'organization' => '', 'custom_user' => null], 500);
        $call->mayLog();
        $call('PATCH', "$path/$f->github", ['private_key_uuid' => null, 'organization' => '']);
        $call('PATCH', "$path/$f->github", ['name' => 'Renamed', 'organization' => ' /acme/ ', 'client_secret' => 'new', 'webhook_secret' => 'hook-secret', 'app_id' => '11', 'installation_id' => 33, 'is_system_wide' => false], 200, 'write');
        $call('PATCH', "$path/$f->github", ['html_url' => 'https://git.example.com/a/', 'private_key_uuid' => 'store-lonely-key'], 200, 'writeSensitive');
        $call('PATCH', "$path/$f->github", ['html_url' => 'https://github.com', 'api_url' => 'https://api.github.com', 'private_key_uuid' => 'store-app-key']);

        // Repositories
        $token = ['match' => '/access_tokens', 'status' => 201, 'body' => ['token' => 'installation-secret']];
        $repositories = "$path/$f->github/repositories";
        foreach (['anonymous' => 401, 'write' => 403, 'read' => 200, 'root' => 200] as $role => $status) {
            // The rule of the first page is last, because "per_page=100" contains "page=1".
            $call->outside(http: [$token, ['match' => 'page=2', 'body' => ['repositories' => [['id' => 7, 'name' => 'A', 'private' => true]]]], ['match' => 'page=3', 'body' => ['repositories' => []]],
                ['match' => 'page=1', 'body' => ['repositories' => [['id' => 2, 'name' => 'b'], ['id' => 1, 'name' => 'a'], ['id' => 3, 'name' => '10'], ['id' => 4, 'name' => '9'], ['id' => 5, 'name' => 'B'], ['id' => 6, 'name' => 'a', 'x' => (object) []]]]]]);
            // The write token has no read ability, and a read token of an admin has write access on the whole team.
            $call('GET', $repositories, null, $status, $role);
        }
        foreach (['member' => 403, 'granted' => 403, 'scoped' => 403, 'foreign' => 404] as $role => $status) {
            $call('GET', $repositories, null, $status, $role);
            $call('GET', "$repositories/acme/app/branches", null, $status, $role);
        }
        foreach ([['status' => 404, 'body' => ['message' => 'Gone']], ['status' => 403, 'body' => 'no'], ['status' => 201, 'body' => ['repositories' => []]], ['status' => 500, 'body' => ['message' => null]], ['body' => 'text'], ['error' => 'connect']] as $i => $reply) {
            $call->mayLog(...isset($reply['error']) ? ['/github-apps'] : []);
            $call->outside(http: [$token, ['match' => '/installation/repositories', ...$reply]]);
            $call('GET', $repositories, null, $reply['status'] ?? (isset($reply['error']) ? 500 : 200));
        }
        $call->mayLog('/github-apps');
        $call->outside(http: [['match' => '/access_tokens', 'status' => 401, 'body' => ['message' => 'Bad']]]);
        $call('GET', $repositories, null, 500);
        $call->outside(http: [$token]);
        $call('GET', "$path/$f->foreignKey/repositories", null, 500);
        $call->mayLog();
        $call->outside(http: [$token, ['match' => '/repos/acme/my.app/branches', 'body' => [['name' => 'main', 'protected' => false], ['name' => 'ünicode/x']]],
            ['match' => '/repos/acme/gone', 'status' => 404, 'body' => ['message' => 'Not Found']], ['match' => '/repos/acme/odd', 'status' => 403, 'body' => 'x']]);
        $call('GET', "$repositories/acme/my.app/branches");
        $call('GET', "$repositories/acme/gone/branches", null, 404);
        $call('GET', "$repositories/acme/odd/branches", null, 403);
        $call('GET', "$repositories/a%20b/x@y/branches", null, 422);
        $call('GET', "$path/999/repositories/acme/app/branches", null, 404);

        // Deletes
        foreach (['anonymous' => 401, 'write' => 403, 'read' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'foreign' => 404] as $role => $status) {
            $call('DELETE', "$path/$f->lonely", null, $status, $role);
        }
        $call('DELETE', "$path/$f->shared", null, 403);
        $f->application->forceFill(['source_id' => $f->github, 'source_type' => GithubApp::class])->saveQuietly();
        $call('DELETE', "$path/$f->github", null, 409);
        $f->application->forceFill(['source_id' => null, 'source_type' => null])->saveQuietly();
        $call->mayLog('/github-apps');
        $call('DELETE', "$path/$f->runner", null, 500);
        $call->mayLog();
        $call('DELETE', "$path/$f->lonely");
        $call('DELETE', "$path/$f->foreignKey");
        $call('DELETE', "$path/$f->github");
        $call('DELETE', "$path/$f->rootGithub", null, 200, 'instance');

        // GitLab
        $path = '/api/v1/gitlab-apps';
        $valid = ['name' => 'New', 'html_url' => 'https://gitlab.example.com//'];
        foreach ($denied as $role => $status) {
            $call('POST', $path, $valid, $status, $role);
            $call('PATCH', "$path/$f->gitlab", ['name' => 'x'], $status, $role);
        }
        $fields = ['name', 'html_url', 'api_url', 'custom_user', 'custom_port', 'group_name', 'client_id', 'client_secret', 'webhook_token', 'redirect_uri', 'is_system_wide'];
        $call('POST', $path, [], 400);
        foreach ([null, 5, ['a' => 1]] as $value) {
            $call('POST', $path, array_fill_keys([...$fields, 'app_secret'], $value), 422);
            $call('PATCH', "$path/$f->gitlab", array_fill_keys(array_diff($fields, $value === null ? ['name', 'html_url', 'api_url', 'custom_user', 'custom_port', 'is_system_wide'] : []), $value), $value === null ? 200 : 422);
        }
        foreach (['name' => str_repeat('a', 256), 'custom_port' => '0', 'group_name' => str_repeat('a', 256), 'client_id' => str_repeat('a', 256), 'redirect_uri' => 'x', 'html_url' => 'https://10.0.0.1', 'api_url' => 'https://localhost/api'] as $field => $value) {
            $call('POST', $path, [...$valid, $field => $value], 422);
            $call('PATCH', "$path/$f->gitlab", [$field => $value], 422);
        }
        $call('POST', $path, [...$valid, 'is_system_wide' => true], 403);
        $call('POST', $path, [...$valid, 'webhook_token' => 'given', 'is_system_wide' => true], 201, 'instance');
        $call('POST', $path, [...$valid, 'webhook_token' => 'given', 'client_secret' => 'cs', 'client_id' => 'ci', 'group_name' => 'g', 'redirect_uri' => 'http://10.0.0.1/cb', 'api_url' => 'https://gitlab.example.com/api/v4/', 'custom_port' => 23], 201, 'writeSensitive');
        $call->random(['webhook_token']);
        $call('POST', $path, $valid, 201, 'write');
        $call('POST', $path, [...$valid, 'webhook_token' => '0', 'is_system_wide' => '0'], 201, 'root');

        $call('PATCH', "$path/$f->otherGitlab", ['name' => 'x'], 404);
        $call('PATCH', "$path/$f->sharedGitlab", ['name' => 'x'], 403);
        $call('PATCH', "$path/$f->gitlab", ['is_system_wide' => 1], 403);
        $call('PATCH', "$path/$f->gitlab", null);
        $call('PATCH', "$path/$f->plainGitlab", ['name' => 'Renamed', 'group_name' => 'acme'], 200, 'writeSensitive');
        $call('PATCH', "$path/$f->gitlab", ['webhook_token' => 'new-token', 'name' => '<i>x', 'client_secret' => 'new', 'app_secret' => 'ignored', 'redirect_uri' => null], 200, 'write');
        $call('PATCH', "$path/$f->gitlab", ['html_url' => 'https://git.example.com/sub/'], 200, 'writeSensitive');
        $call('PATCH', "$path/$f->gitlab", ['api_url' => 'https://git.example.com/api/', 'custom_port' => '2222', 'unknown' => 1]);
        foreach (['anonymous' => 401, 'write' => 403, 'member' => 403, 'scoped' => 403, 'foreign' => 404] as $role => $status) {
            $call('DELETE', "$path/$f->gitlab", null, $status, $role);
        }
        $call('DELETE', "$path/$f->sharedGitlab", null, 403);
        $f->application->forceFill(['source_id' => $f->gitlab, 'source_type' => GitlabApp::class])->saveQuietly();
        $call('DELETE', "$path/$f->gitlab", null, 409);
        Application::query()->whereKey($f->application->id)->update(['deleted_at' => now()]);
        $call('DELETE', "$path/$f->gitlab");
        $call('DELETE', "$path/$f->gitlab", null, 404);
    },
];
