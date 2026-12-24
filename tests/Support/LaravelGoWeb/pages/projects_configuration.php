<?php

use App\Models\Server;
use App\Models\StandaloneDocker;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

const CONFIG_PAGE = '/project/project-shop/environment/env-staging/configuration';

/** The columns of a git link, with its server, and optional its destination. */
function configLink(bool $destination = false, array $more = []): array
{
    $server = Server::where('name', 'Node 10')->value('id');

    return ['repository' => 'https://github.com/acme/web', 'branch' => 'main', 'file_path' => 'coolify.json', 'auto_apply' => true, 'read_server_id' => $server, 'webhook_secret' => Crypt::encryptString('hook'), 'created_at' => '2026-01-01',
        ...($destination ? ['destination_type' => StandaloneDocker::class, 'destination_id' => DB::table('standalone_dockers')->where('server_id', $server)->value('id')] : []), ...$more];
}

function configFile(string $image = 'nginx'): string
{
    return (string) json_encode(['version' => 1, 'resources' => ['web' => ['type' => 'application', 'build_pack' => 'dockerimage', 'image' => $image, 'ports_exposes' => '80']], 'environments' => ['staging' => ['branch' => 'main']]]);
}

const CONFIG_PLAN = ['changes' => [['kind' => 'create', 'key' => 'web'], ['kind' => 'update', 'key' => 'db', 'path' => 'image', 'from' => 'postgres:16', 'to' => 'postgres:17', 'destructive' => true], ['kind' => 'remove', 'key' => 'old', 'destructive' => true],
    ['kind' => 'update', 'key' => 'db', 'path' => 'env.TOKEN', 'secret' => true, 'from' => null, 'to' => null], ['kind' => 'update', 'key' => 'db', 'path' => 'limits', 'from' => null, 'to' => ['cpu' => 1, 'swap' => true]]],
    'errors' => [], 'warnings' => ['web is not managed by coolify.json.', 'Odd'], 'missing_required' => ['web' => ['TOKEN']]];

/** Revisions in every state. */
function configRevisions(string $newest = 'waiting_approval'): void
{
    $link = DB::table('environment_config_links')->where('uuid', 'link-env-staging')->value('id');
    foreach (['applied', 'failed', 'superseded', 'applying', 'planned', 'skipped', $newest] as $i => $status) {
        $id = DB::table('environment_config_revisions')->insertGetId(['uuid' => "config-$i", 'link_id' => $link, 'trigger' => ['push', 'api', 'link', 'retry', 'push', 'push', 'push'][$i], 'status' => $status, 'commit_sha' => $i % 3 === 1 ? null : str_repeat((string) $i, 40),
            'plan' => json_encode($i === 2 ? ['changes' => []] : CONFIG_PLAN), 'error' => $status === 'failed' ? 'It <b>failed</b>.' : null, 'file_contents' => $i === 4 ? null : Crypt::encryptString(configFile()), 'file_hash' => 'x', 'applied_at' => $i === 0 ? fixtureNow()->subHours(2) : null,
            'created_at' => fixtureNow()->subHours(20 - $i), 'updated_at' => fixtureNow()]);
        if ($i === 0) {
            DB::table('environment_config_links')->where('id', $link)->update(['last_applied_revision_id' => $id]);
        }
    }
}

describe('configuration page', function () {
    it('has the same props', function (string $user, string $mode, ?string $newest = null, array $grant = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $mode, $newest, $grant) {
            openShop($lab);
            if ($mode !== 'none') {
                linkEnvironment('env-staging', null, link: configLink($mode === 'suspended', ['mode' => $mode === 'api' ? 'api' : 'git', 'suspended_at' => $mode === 'suspended' ? '2026-01-02' : null, 'created_at' => $newest === null ? fixtureNow()->subMinute() : '2026-01-01']));
                if ($newest !== null) {
                    configRevisions($newest);
                }
            }
            if ($mode === 'suspended') {
                DB::table('standalone_dockers')->insert(['uuid' => 'second-network', 'name' => 'second', 'network' => 'second', 'server_id' => Server::where('name', 'Node 10')->value('id')]);
            }
            if ($grant !== []) {
                grantInBakery($lab, $grant);
            }
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->visit(CONFIG_PAGE);
            $browser->visit('/project/project-cars/environment/env-cars/configuration');
            $browser->visit('/project/project-shop/environment/none/configuration');
            $browser->get(CONFIG_PAGE.'/export', ['Accept' => 'application/json']);
        });
    })->with([
        ['owner', 'none'], ['owner', 'git'], ['owner', 'git', 'waiting_approval'], ['owner', 'git', 'failed'], ['owner', 'git', 'applying'], ['owner', 'api', 'applied'], ['owner', 'suspended', 'applied'],
        ['member', 'none'], ['member', 'git', 'waiting_approval'], ['granted', 'git', 'failed'], ['guarded', 'git', 'waiting_approval'], ['granted', 'git', 'waiting_approval', ['environment', 'env-staging', 'root']], ['granted', 'git', 'failed', ['resource', 'postgres-shop', 'read']],
    ]);

    it('changes the link', function (string $path, array $form = [], string $user = 'owner', string $mode = 'git', string $newest = 'waiting_approval', array $grant = [], bool $elsewhere = false) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($path, $form, $user, $mode, $newest, $grant, $elsewhere) {
            openShop($lab);
            if ($mode !== 'none') {
                linkEnvironment('env-staging', null, link: configLink(false, ['mode' => $mode]));
                configRevisions($newest);
            }
            if ($grant !== []) {
                grantInBakery($lab, $grant);
            }
            $browser->random(['uuid', 'webhook_secret', 'state_hash', 'Authorization', 'authorization'], false);
            $browser->outside(http: [
                ['match' => 'coolify.json', 'status' => 200, 'body' => json_encode(['type' => 'file', 'encoding' => 'base64', 'size' => 10, 'content' => base64_encode(configFile('nginx:2'))])],
                ['match' => '/commits/', 'status' => 200, 'body' => json_encode(['sha' => str_repeat('a', 40)])], ['match' => '/branches/', 'status' => 200, 'body' => json_encode(['commit' => ['sha' => str_repeat('a', 40)]])],
            ]);
            accountLogin($browser, $user);
            $browser->visit('/projects');
            if ($elsewhere) {
                $lab->writeSession($browser->sessionId(), [...$lab->rawSession($browser->sessionId()), 'currentTeam' => $lab->ids['teams']['garage']]);
            }
            $headers = ['Accept' => 'application/json', 'Content-Type' => 'application/json'];
            $path === '' ? $browser->send('DELETE', CONFIG_PAGE, [], [...$headers, 'X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP'])]) : $browser->post(CONFIG_PAGE.$path, fillCreate($form), $headers);
        });
    })->with(function () {
        $place = ['destination_uuid' => 'network:node 2'];
        $connect = ['source_type' => 'public', 'repository' => 'https://github.com/acme/web', 'branch' => 'main', 'file_path' => '/coolify.json', 'destination_uuid' => 'network:Node 10'];
        foreach (['/suspend', '/resume', '/resume/preview', '/auto-apply', '', '/server', '/server/preview', '/connect', '/connect/preview', '/revisions/config-6/approve', '/revisions/config-3/release', '/revisions/config-1/retry'] as $path) {
            $form = str_contains($path, 'server') ? $place : (str_contains($path, 'connect') ? $connect : ['password' => 'password']);
            yield "owner $path" => [$path, $form];
            yield "member $path" => [$path, $form, 'member'];
            yield "granted $path" => [$path, $form, 'granted'];
            yield "without a link $path" => [$path, $form, 'owner', 'none'];
            yield "api $path" => [$path, $form, 'owner', 'api'];
        }
        yield from [
            'auto apply on' => ['/auto-apply', ['auto_apply' => true]], 'wrong server' => ['/server', ['destination_uuid' => 'none']], 'foreign server' => ['/server', ['destination_uuid' => 'network:Foreign']], 'preview wrong server' => ['/server/preview', []],
            'connect nothing' => ['/connect', [], 'owner', 'none'], 'connect lists' => ['/connect', ['repository' => ['a'], 'source_type' => ['b']], 'owner', 'none'], 'connect path' => ['/connect', [...$connect, 'file_path' => '../x'], 'owner', 'none'],
            'connect foreign server' => ['/connect', [...$connect, 'destination_uuid' => 'network:Foreign'], 'owner', 'none'], 'connect app' => ['/connect', [...$connect, 'repository' => 'acme/web', 'source_type' => 'github_app', 'source_uuid' => 'github-one'], 'owner', 'none'],
            'connect foreign app' => ['/connect', [...$connect, 'source_type' => 'github_app', 'source_uuid' => 'github-garage'], 'owner', 'none'], 'connect without a source' => ['/connect/preview', [...$connect, 'source_type' => 'deploy_key'], 'owner', 'none'],
            'approve with data' => ['/revisions/config-6/approve', ['password' => 'password', 'delete_data' => ['old', 'web', 5]]], 'approve wrong password' => ['/revisions/config-6/approve', ['password' => 'x']], 'approve applied' => ['/revisions/config-0/approve', ['password' => 'password']],
            'approve unknown' => ['/revisions/none/approve', ['password' => 'password']], 'approve by a grant' => ['/revisions/config-6/approve', ['password' => 'password'], 'granted', 'git', 'waiting_approval', ['environment', 'env-staging', 'root']],
            'retry by a grant' => ['/revisions/config-1/retry', [], 'granted', 'git', 'waiting_approval', ['environment', 'env-staging', 'write']], 'retry without a file' => ['/revisions/config-4/retry'], 'release applied' => ['/revisions/config-0/release'],
            'another team in the session' => ['/suspend', [], 'owner', 'git', 'waiting_approval', [], true],
        ];
    });
});
