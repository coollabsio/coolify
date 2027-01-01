<?php

use App\Models\Application;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentConfigRevision;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\PrivateKey;
use App\Models\Server;
use Tests\Support\LaravelGoWrites\Support\Calls;

$link = fn (object $side, string $uuid, array $attributes = []): EnvironmentConfigLink => EnvironmentConfigLink::forceCreate($attributes + [
    'uuid' => $uuid, 'environment_id' => $side->environment->id, 'mode' => 'git', 'repository' => 'acme/shop', 'branch' => 'main', 'file_path' => 'coolify.json',
    'webhook_secret' => 'secret', 'read_server_id' => $side->server->id, 'destination_type' => $side->destination->getMorphClass(), 'destination_id' => $side->destination->id, 'auto_apply' => true,
]);
$revision = fn (EnvironmentConfigLink $link, string $uuid, string $status, array $attributes = []): EnvironmentConfigRevision => EnvironmentConfigRevision::forceCreate($attributes + [
    'uuid' => $uuid, 'link_id' => $link->id, 'trigger' => 'push', 'commit_sha' => str_repeat('a', 40), 'status' => $status,
    'plan' => ['changes' => [
        ['kind' => 'remove', 'key' => 'old', 'path' => '', 'destructive' => true, 'secret' => false, 'from' => 'application', 'to' => null],
        ['kind' => 'update', 'key' => 'web', 'path' => 'image.tag', 'destructive' => false, 'secret' => false, 'from' => '1', 'to' => '2'],
    ], 'errors' => [], 'destructive' => true],
]);

return [
    'fixtures' => function (object $f) use ($link, $revision): void {
        $f->link = $link($f, 'store-link');
        $f->other->link = $link($f->other, 'other-link');
        $f->second = $f->server->standaloneDockers()->forceCreate(['uuid' => 'store-second', 'name' => 'second', 'network' => 'second', 'server_id' => $f->server->id]);
        $f->web = Application::factory()->create($f->location + ['uuid' => 'store-web', 'name' => 'web']);
        $f->web->forceFill(['config_key' => 'web'])->saveQuietly();
        $away = Server::factory()->create(['uuid' => 'store-away', 'team_id' => $f->team->id]);
        $away->forceFill(['server_metadata' => ['transfer' => ['status' => 'transferred']]])->save();
        foreach ([$f, $f->other] as $side) {
            $key = PrivateKey::query()->where('team_id', $side->team->id)->first() ?? PrivateKey::factory()->create(['team_id' => $side->team->id]);
            $key->forceFill(['uuid' => "$side->name-key"])->saveQuietly();
            foreach (['github' => GithubApp::class, 'gitlab' => GitlabApp::class, 'gitea' => GiteaApp::class] as $name => $class) {
                $urls = ['api_url' => "https://$name.example.com", 'html_url' => "https://$name.example.com", 'team_id' => $side->team->id, 'is_public' => false];
                $class::forceCreate($urls + ['uuid' => "$side->name-$name", 'name' => $name] + ($name === 'gitlab' ? ['access_token' => 'token'] : []));
            }
        }
        GitlabApp::forceCreate(['uuid' => 'store-gitlab-unconnected', 'name' => 'new', 'api_url' => 'https://gitlab.com', 'html_url' => 'https://gitlab.com', 'team_id' => $f->team->id, 'is_public' => false]);
        GithubApp::query()->where('uuid', 'other-github')->update(['is_system_wide' => true]);

        $held = [['application_uuid' => 'store-web', 'commit_sha' => str_repeat('b', 40)], ['application_uuid' => 'missing', 'commit_sha' => null], ['application_uuid' => 'store-application', 'commit_sha' => null]];
        foreach (['planned', 'waiting_approval', 'applying', 'applied', 'failed'] as $status) {
            $revision($f->link, "store-$status", $status, ['held_deployments' => $held]);
        }
        $revision($f->link, 'store-applying-api', 'applying', ['trigger' => 'api', 'commit_sha' => null]);
        $revision($f->link, 'store-waiting-again', 'waiting_approval');
        $revision($f->link, 'store-waiting-empty', 'waiting_approval', ['plan' => null]);
        $revision($f->other->link, 'other-waiting', 'waiting_approval');
        $f->link->update(['pending_commit_sha' => str_repeat('c', 40), 'pending_pushed_at' => now(), 'pending_held_deployments' => ['store-application', 'store-web']]);
    },

    'run' => function (object $f, Calls $call): void {
        $call->random(['webhook_secret']);
        // Create
        $api = ['project' => 'New', 'environment' => 'production', 'mode' => 'api'];
        $git = ['project' => 'Store', 'environment' => 'Feature/One', 'mode' => 'git', 'repository' => 'acme/shop', 'branch' => 'main', 'source_type' => 'public', 'server_uuid' => 'store-server'];
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'scopedResource' => 403] as $role => $status) {
            $call('POST', '/api/v1/config/links', $api, $status, $role);
        }
        foreach ([
            [], ['mode' => 'x', 'project' => 5, 'environment' => null, 'auto_apply' => 'yes'], ['mode' => 'git'] + $api, ['source_type' => 'svn'] + $git, ['branch' => 'a..b'] + $git, ['branch' => 7] + $git,
            ['source_type' => 'github_app'] + $git, ['file_path' => '../coolify.json'] + $git, ['file_path' => "a\nb"] + $git, ['file_path' => '/a/..'] + $git, ['file_path' => str_repeat('a', 256)] + $git, ['server_uuid' => ''] + $git,
            ['project' => str_repeat('p', 256)] + $api, ['repository' => 'https://example.com/a b'] + $git, ['repository' => str_repeat('r', 501)] + $git, ['repository' => 'http://127.0.0.1/a/b;id'] + $git,
            ['server_uuid' => 'other-server'] + $git, ['server_uuid' => 'store-away'] + $git, ['server_uuid' => 'missing'] + $api, ['destination_uuid' => 'other-destination'] + $git,
            ['source_type' => 'github_app', 'source_uuid' => 'missing'] + $git, ['source_type' => 'gitea_app', 'source_uuid' => 'other-gitea'] + $git, ['source_type' => 'gitlab_app', 'source_uuid' => 'store-gitlab-unconnected'] + $git,
            ['source_type' => 'deploy_key', 'source_uuid' => 'other-key'] + $git,
        ] as $body) {
            // An environment that exists. PHP clears the search cache for a new one also when the request then fails.
            $place = in_array($body['project'] ?? null, ['Store', 'New'], true) ? ['project' => 'Elsewhere', 'environment' => 'production'] : [];
            $call('POST', '/api/v1/config/links', $place + $body, 422);
        }
        $call('POST', '/api/v1/config/links', ['project' => 'Store', 'environment' => 'production'] + $api, 409);
        // auto_apply, which is the default, needs the deploy ability.
        $call('POST', '/api/v1/config/links', $api, 403, 'write');
        $call('POST', '/api/v1/config/links', ['auto_apply' => true] + $api, 403, 'write');
        $call('POST', '/api/v1/config/links', ['auto_apply' => false] + $api, 201, 'write');
        $call('POST', '/api/v1/config/links', $api, 409);
        $call('POST', '/api/v1/config/links', ['project' => 'Api <b>two</b>', 'environment' => 'Stage', 'server_uuid' => 'store-server', 'destination_uuid' => 'store-second', 'auto_apply' => '0', 'repository' => 'ignored'] + $api, 201);
        $call('POST', '/api/v1/config/links', $git, 201);
        // These routes keep the text as it is, also spaces and empty strings.
        $call('POST', '/api/v1/config/links', ['project' => ' Spaced ', 'environment' => ' one '] + $api, 201);
        $call('POST', '/api/v1/config/links', ['environment' => 'Empty', 'file_path' => '', 'destination_uuid' => ''] + $git, 201);
        $sources = ['github_app' => 'store-github', 'gitlab_app' => 'store-gitlab', 'gitea_app' => 'store-gitea', 'deploy_key' => 'store-key'];
        foreach ($sources as $type => $uuid) {
            $call('POST', '/api/v1/config/links', ['environment' => $type, 'source_type' => $type, 'source_uuid' => $uuid, 'file_path' => 'deploy/coolify.json', 'destination_uuid' => 'store-destination'] + $git, 201);
        }
        $call('POST', '/api/v1/config/links', ['environment' => 'wide', 'source_type' => 'github_app', 'source_uuid' => 'other-github', 'repository' => 'https://github.com/acme/shop.git', 'file_path' => null] + $git, 201);

        // Suspend
        foreach (['anonymous' => 401, 'read' => 403, 'member' => 403, 'granted' => 403, 'foreign' => 404, 'scopedElsewhere' => 403] as $role => $status) {
            $call('POST', '/api/v1/config/links/store-link/suspend', null, $status, $role);
        }
        $call('POST', '/api/v1/config/links/missing/suspend', null, 404);
        $call('POST', '/api/v1/config/links/store-link/suspend', null, 200, 'write');
        $call('POST', '/api/v1/config/links/store-link/suspend', null, 200);

        // Release
        $release = fn (string $uuid): string => "/api/v1/config/revisions/$uuid/release";
        foreach (['anonymous' => 401, 'read' => 403, 'member' => 403, 'granted' => 403, 'foreign' => 404, 'scopedElsewhere' => 403] as $role => $status) {
            $call('POST', $release('store-applying'), null, $status, $role);
        }
        $call('POST', $release('missing'), null, 404);
        $call('POST', $release('store-applied'), null, 200);
        $call('POST', $release('store-applying'), null, 200, 'write');
        $call('POST', $release('store-applying'), null, 200);
        $call('POST', $release('store-applying-api'), null, 200);

        // Approve
        $approve = fn (string $uuid): string => "/api/v1/config/revisions/$uuid/approve";
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 403, 'scopedResource' => 403] as $role => $status) {
            $call('POST', $approve('store-waiting_approval'), null, $status, $role);
        }
        $call('POST', $approve('missing'), null, 404);
        foreach (['store-planned', 'store-failed'] as $uuid) {
            $call('POST', $approve($uuid), null, 422);
        }
        foreach (['x', null, ['web'], ['old', 5], ['old', ['old']]] as $data) {
            $call('POST', $approve('store-waiting_approval'), ['delete_data' => $data], 422);
        }
        $call('POST', $approve('store-waiting-empty'), ['delete_data' => ['old']], 422);
        $call('POST', $approve('store-waiting_approval'), ['delete_data' => ['x' => 'old']], 200);
        $call('POST', $approve('store-waiting_approval'), null, 422);
        $call('POST', $approve('store-waiting-again'), null, 200);
        $call('POST', $approve('store-waiting-empty'), ['delete_data' => []], 200);

        // Disconnect
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'foreign' => 404, 'scopedElsewhere' => 403] as $role => $status) {
            $call('DELETE', '/api/v1/config/links/store-link', null, $status, $role);
        }
        $call('DELETE', '/api/v1/config/links/missing', null, 404);
        $call('DELETE', '/api/v1/config/links/store-link', null, 200);
        $call('DELETE', '/api/v1/config/links/store-link', null, 404);
    },
];
