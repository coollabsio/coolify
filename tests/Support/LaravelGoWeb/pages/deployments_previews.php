<?php

use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\GithubApp;
use Illuminate\Support\Facades\DB;

const WEB_PREVIEWS = WEB_APP.'/preview-deployments';

/** A preview of "app-shop"; its id is the pull request plus 500. */
function webPreview(int $pullRequest = 7, array $row = []): int
{
    $id = 500 + $pullRequest;
    foreach (['domain_dns_statuses', 'domain_port_overrides', 'docker_compose_domains'] as $json) {
        if (is_array($row[$json] ?? null)) {
            $row[$json] = json_encode($row[$json]);
        }
    }
    DB::table('application_previews')->insert(['id' => $id, 'uuid' => "preview-$pullRequest", 'application_id' => webApp()->id, 'pull_request_id' => $pullRequest,
        'pull_request_html_url' => "https://github.com/shop/app/pull/$pullRequest", 'status' => 'running:healthy', 'created_at' => '2026-05-01 10:00:00', 'updated_at' => '2026-05-01 10:00:00', ...$row]);

    return $id;
}

function webKeyOf(string $url, string $service = ''): string
{
    return hash('sha256', "$url|$service");
}

function webGithubSource(): void
{
    webApp(['git_repository' => 'https://github.com/shop/app.git', 'source_type' => GithubApp::class, 'source_id' => webSources()['github']]);
}

describe('preview deployments section', function () {
    it('has the same props for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            webServersWork();
            webApp(['fqdn' => 'https://shop.example.com:8080/a,https://other.example.com', 'preview_url_template' => '{{pr_id}}.{{domain}}', 'max_restart_count' => 5], ['is_preview_deployments_enabled' => true, 'is_pr_deployments_public_enabled' => true]);
            $sha = str_repeat('ab', 20);
            webPreview(7, ['fqdn' => 'https://7.shop.example.com,http://www.x.example.com/path', 'domain_port_overrides' => ['http://www.x.example.com/path' => 4000], 'domain_dns_statuses' => [webKeyOf('https://7.shop.example.com') => ['status' => 'ok', 'message' => 'Fine <b>', 'check_id' => null]]]);
            webPreview(8, ['status' => 'exited:unhealthy', 'restart_limit_reached' => true, 'restart_count' => 3, 'pull_request_html_url' => 'javascript:x', 'approved_commit' => $sha, 'docker_registry_image_tag' => 'v1']);
            webPreview(9, ['pending_approval_commit' => $sha, 'is_fork_pull_request' => true]);
            webPreview(10, ['pending_approval_commit' => $sha, 'pull_request_html_url' => 'https://gitlab.com/shop/app/-/merge_requests/10/']);
            webPreview(11, ['deleted_at' => now()]);
            $browser->login($user);
            $browser->visit(WEB_PREVIEWS);
            webApp([], ['is_pr_deployments_public_approval_required' => false, 'is_static' => true]);
            $browser->visit(WEB_PREVIEWS);
        });
    })->with(WEB_ACCESS);

    it('has the same props for each application', function (array $app, array $preview, bool $github = false) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($app, $preview, $github) {
            webServersWork();
            if ($github) {
                webGithubSource();
            }
            webApp($app);
            webPreview(7, $preview);
            $browser->login();
            $browser->visit(WEB_PREVIEWS);
        });
    })->with([
        'Compose' => [['build_pack' => 'dockercompose', 'docker_compose_raw' => WEB_PREVIEW_FILE], ['docker_compose_domains' => ['web' => ['domain' => 'https://7.web.example.com, https://b.example.com', 'redirect' => 'www'], 'api_v2' => ['domain' => 'https://7.api.example.com'], 'gone' => ['domain' => 'https://gone.example.com']], 'domain_port_overrides' => ['https://7.web.example.com' => 5000]]],
        'Compose that is not valid' => [['build_pack' => 'dockercompose', 'docker_compose_raw' => "services: [\n"], []], 'Compose without a file' => [['build_pack' => 'dockercompose', 'docker_compose_raw' => null], []],
        'Docker image' => [['build_pack' => 'dockerimage', 'ports_exposes' => null], ['fqdn' => 'https://a.example.com', 'docker_registry_image_tag' => 'v1']], 'GitHub App' => [[], [], true], 'without a domain' => [['fqdn' => null], ['fqdn' => null]],
    ]);

    it('saves the settings', function (string $user, string $action, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $action, $form) {
            $browser->login($user);
            $browser->post(WEB_PREVIEWS.$action, $form, WEB_JSON);
        });
    })->with(function () {
        $form = ['isPreviewDeploymentsEnabled' => true, 'isPrDeploymentsPublicEnabled' => true, 'useProductionValuesInPreviews' => false];

        return [
            'settings' => ['owner', '/settings', $form], 'no settings' => ['owner', '/settings', []], 'settings as member' => ['member', '/settings', $form], 'settings as granted' => ['granted', '/settings', $form],
            'approval' => ['owner', '/fork-approval', ['isPrDeploymentsPublicApprovalRequired' => false]], 'no approval' => ['owner', '/fork-approval', []], 'approval as member' => ['member', '/fork-approval', ['isPrDeploymentsPublicApprovalRequired' => false]],
            'template' => ['owner', '/template', ['previewUrlTemplate' => ' {{random}} .{{domain}}']], 'no template' => ['owner', '/template', []], 'reset' => ['owner', '/template', ['reset' => true]], 'template as member' => ['member', '/template', ['reset' => true]], 'without access' => ['undecided', '/settings', $form],
        ];
    });

    it('approves a commit', function (string $user, mixed $commit, array $row = [], int $id = 507) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $commit, $row, $id) {
            webPreview(7, $row);
            webPreview(8);
            DB::table('application_previews')->where('id', 508)->update(['application_id' => webOtherApp()]);
            $browser->random(['deployment_uuid', 'redirect'])->login($user);
            $browser->post(WEB_PREVIEWS.'/approve', ['previewId' => $id, 'commit' => $commit], WEB_JSON);
        });
    })->with(function () {
        $sha = str_repeat('ab', 20);

        return [
            'waiting' => ['owner', $sha, ['pending_approval_commit' => $sha]], 'approved before' => ['owner', $sha, ['approved_commit' => $sha]], 'another commit' => ['owner', $sha, ['pending_approval_commit' => str_repeat('cd', 20)]], 'nothing waits' => ['owner', $sha],
            'no commit' => ['owner', null, ['pending_approval_commit' => $sha]], 'member' => ['member', $sha, ['pending_approval_commit' => $sha]], 'granted' => ['granted', $sha, ['pending_approval_commit' => $sha]], 'missing' => ['owner', $sha, [], 1], 'preview of another application' => ['owner', $sha, [], 508],
        ];
    });

    it('lists the pull requests', function (string $user, bool $github, int $status = 200, mixed $body = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $github, $status, $body) {
            if ($github) {
                webGithubSource();
            }
            $browser->outside([], optionalReplies([
                ['match' => '/access_tokens', 'status' => 201, 'body' => ['token' => 'installation-secret', 'expires_at' => '2030-01-01T00:00:00Z']],
                ['match' => '/pulls', 'status' => $status, 'headers' => ['X-RateLimit-Remaining' => '42', 'X-RateLimit-Reset' => '1777600000'], 'body' => $body ?? [
                    ['number' => 9, 'title' => 'Nine <b>', 'html_url' => 'https://github.com/shop/app/pull/9'], ['number' => 7, 'title' => null, 'html_url' => 'javascript:x'], ['title' => 'None']]],
                ['match' => 'api.github.com', 'status' => 200, 'headers' => ['Date' => gmdate('D, d M Y H:i:s').' GMT'], 'body' => ['ok' => true]],
            ]))->random(['authorization'])->login($user);
            $browser->post(WEB_PREVIEWS.'/pull-requests', [], WEB_JSON);
        });
    })->with(['owner' => ['owner', true], 'no GitHub App' => ['owner', false], 'member' => ['member', true], 'failure' => ['owner', true, 404, ['message' => 'Not <found>']]]);

    it('adds a preview', function (string $user, array $form, array $app = [], ?array $row = null, string $action = '/add') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form, $app, $row, $action) {
            webApp($app + ['fqdn' => 'https://shop.example.com:8080/a', 'preview_url_template' => '{{pr_id}}.{{domain}}']);
            if ($row !== null) {
                webPreview(7, $row);
            }
            $browser->random(['uuid', 'deployment_uuid', 'redirect'])->login($user);
            $browser->post(WEB_PREVIEWS.$action, $form, WEB_JSON);
        });
    })->with(function () {
        $url = ['pullRequestId' => 7, 'htmlUrl' => 'https://github.com/shop/app/pull/7'];
        $image = ['build_pack' => 'dockerimage'];

        return [
            'add' => ['owner', $url], 'add as member' => ['member', $url], 'add as granted' => ['granted', $url], 'add nothing' => ['owner', []], 'add without a URL' => ['owner', ['pullRequestId' => 7]], 'add a bad URL' => ['owner', ['htmlUrl' => 'javascript:x'] + $url],
            'add again' => ['owner', $url, [], ['fqdn' => 'https://mine.example.com,https://shop.example.com:8080/a']], 'add without a domain' => ['owner', $url, ['fqdn' => null]],
            'add an image' => ['owner', ['pullRequestId' => 7, 'dockerTag' => 'v2'], $image], 'add an image again' => ['owner', ['pullRequestId' => 7, 'dockerTag' => 'v2'], $image, ['docker_registry_image_tag' => 'v1']], 'add a bad tag' => ['owner', ['pullRequestId' => 7, 'dockerTag' => 'v 2'], $image],
            'add and deploy' => ['owner', $url + ['deploy' => true]], 'add and deploy as member' => ['member', $url + ['deploy' => true]], 'deploy without a URL' => ['owner', ['pullRequestId' => 7, 'deploy' => true]], 'deploy a bad URL' => ['owner', ['htmlUrl' => 'x', 'deploy' => true] + $url],
            'deploy' => ['owner', ['pullRequestId' => 7], [], [], '/deploy'], 'deploy without cache' => ['owner', ['pullRequestId' => 7, 'forceRebuild' => true], $image, ['docker_registry_image_tag' => 'v1'], '/deploy'], 'deploy as member' => ['member', ['pullRequestId' => 7], [], [], '/deploy'], 'deploy as granted' => ['granted', ['pullRequestId' => 7], [], [], '/deploy'], 'deploy nothing' => ['owner', [], [], [], '/deploy'],
            'manual' => ['owner', ['manualPullRequestId' => ' 7 ', 'manualDockerTag' => ' v3 '], $image, null, '/manual'], 'manual without a tag' => ['owner', ['manualPullRequestId' => 7], $image, null, '/manual'], 'manual without an image' => ['owner', ['manualPullRequestId' => 7, 'manualDockerTag' => 'v3'], [], null, '/manual'], 'manual with bad values' => ['owner', ['manualPullRequestId' => 0, 'manualDockerTag' => 'a b'], $image, null, '/manual'], 'manual as member' => ['member', [], $image, null, '/manual'],
        ];
    });

    it('adds a preview of a Compose application', function (array $form, ?array $domains, bool $github = false, ?array $row = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $domains, $github, $row) {
            webServersWork();
            if ($github) {
                webGithubSource();
            }
            webApp(['build_pack' => 'dockercompose', 'docker_compose_raw' => WEB_PREVIEW_FILE, 'preview_url_template' => '{{pr_id}}.{{domain}}', 'docker_compose_domains' => $domains === null ? null : json_encode($domains)]);
            if ($row !== null) {
                webPreview(7, $row);
            }
            $browser->outside([], optionalReplies([
                ['match' => '/access_tokens', 'status' => 201, 'body' => ['token' => 'installation-secret', 'expires_at' => '2030-01-01T00:00:00Z']], ['match' => '/pulls/7', 'status' => 200, 'body' => ['head' => ['repo' => ['id' => 5]], 'base' => ['repo' => ['id' => 5]]]],
                ['match' => 'api.github.com', 'status' => 200, 'headers' => ['Date' => gmdate('D, d M Y H:i:s').' GMT'], 'body' => ['ok' => true]],
            ]))->random(['uuid', 'authorization'])->login();
            $browser->post(WEB_PREVIEWS.'/add', $form, WEB_JSON);
        });
    })->with([
        'new' => [['pullRequestId' => 7, 'htmlUrl' => 'https://github.com/shop/app/pull/7'], ['web' => ['domain' => 'https://web.example.com:3000']]], 'of a GitHub App' => [['pullRequestId' => 7, 'htmlUrl' => 'https://github.com/shop/app/pull/7'], null, true],
        'without a URL' => [['pullRequestId' => 7], null], 'again' => [['pullRequestId' => 7], ['web' => ['domain' => 'https://web.example.com']], false, ['docker_compose_domains' => ['web' => ['domain' => 'https://mine.example.com']]]],
    ]);

    it('stops a preview', function (string $user, array $form, array $server = [], ?array $ssh = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form, $server, $ssh) {
            webServersWork($server);
            webPreview(7);
            webPreview(8);
            $container = fn (string $name, int $pull): string => json_encode(['ID' => $name, 'Names' => $name, 'Image' => 'x', 'State' => 'running', 'Labels' => 'coolify.managed=true,coolify.applicationId='.webApp()->id.",coolify.pullRequestId=$pull"]);
            $browser->outside($ssh ?? [['match' => 'docker ps', 'stdout' => implode("\n", [$container('app-shop-1', 0), $container('app-shop-pr-7', 7), $container('app-shop-pr-8', 8)]), 'optional' => true]])->login($user);
            $browser->post(WEB_PREVIEWS.'/stop', $form, WEB_JSON);
        });
    })->with(['owner' => ['owner', ['pullRequestId' => 7]], 'other user' => ['owner', ['pullRequestId' => 7], ['user' => 'ubuntu']], 'member' => ['member', ['pullRequestId' => 7]], 'nothing' => ['owner', []], 'failure' => ['owner', ['pullRequestId' => 7], [], [['match' => 'docker', 'exit_code' => 1, 'stderr' => 'no <docker>']]]]);

    it('deletes a preview', function (string $user, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form) {
            webPreview(7, ['fqdn' => 'https://a.example.com']);
            $browser->login($user);
            $browser->post(WEB_PREVIEWS.'/delete', $form, WEB_JSON);
        });
    })->with(['owner' => ['owner', ['pullRequestId' => 7]], 'missing' => ['owner', ['pullRequestId' => 8]], 'nothing' => ['owner', []], 'member' => ['member', ['pullRequestId' => 7]], 'granted' => ['granted', ['pullRequestId' => 7]]]);

    it('saves the image tag', function (string $user, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form) {
            webApp(['build_pack' => 'dockerimage']);
            webPreview(7, ['docker_registry_image_tag' => 'v1']);
            $browser->login($user);
            $browser->post(WEB_PREVIEWS.'/docker-tag', $form, WEB_JSON);
        });
    })->with(['new tag' => ['owner', ['previewId' => 507, 'dockerTag' => 'v2']], 'same tag' => ['owner', ['previewId' => 507, 'dockerTag' => 'v1']], 'no tag' => ['owner', ['previewId' => 507]], 'bad tag' => ['owner', ['previewId' => 507, 'dockerTag' => 'a b']], 'missing' => ['owner', ['previewId' => 1, 'dockerTag' => 'v2']], 'member' => ['member', ['previewId' => 507, 'dockerTag' => 'v2']]]);

    it('changes the domains', function (string $user, array $form, array $row = [], array $app = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form, $row, $app) {
            webServersWork();
            webApp($app + ['fqdn' => 'https://shop.example.com:8080/a', 'ports_exposes' => '3000', 'preview_url_template' => '{{pr_id}}.{{domain}}']);
            webPreview(7, $row + ['fqdn' => 'https://a.example.com,https://b.example.com/x', 'domain_port_overrides' => ['https://b.example.com/x' => 4000],
                'domain_dns_statuses' => [webKeyOf('https://a.example.com') => ['status' => 'ok', 'message' => 'Fine', 'check_id' => 'one'], webKeyOf('https://b.example.com/x') => ['status' => 'checking', 'message' => 'Checking', 'check_id' => 'two']]]);
            if (($form['event']['teamId'] ?? null) === 'own') {
                $form['event']['teamId'] = webTeam();
            }
            $browser->random(['checkId', 'check_id', 'host'], false)->login($user);
            $browser->post(WEB_PREVIEWS.'/domains', $form + ['previewId' => 507], WEB_JSON);
        });
    })->with(function () {
        $parts = fn (string $host, string $port = '', string $scheme = 'https', string $path = ''): array => ['parts' => compact('scheme', 'host', 'port', 'path')];
        [$a, $b] = [webKeyOf('https://a.example.com'), webKeyOf('https://b.example.com/x')];
        $compose = ['build_pack' => 'dockercompose', 'docker_compose_raw' => WEB_PREVIEW_FILE, 'docker_compose_domains' => json_encode(['web' => ['domain' => 'https://web.example.com:3000,https://two.example.com']])];
        $domains = ['fqdn' => 'https://7.web.example.com', 'domain_port_overrides' => null, 'domain_dns_statuses' => null, 'docker_compose_domains' => ['web' => ['domain' => 'https://7.web.example.com', 'redirect' => 'www']]];
        $web = webKeyOf('https://7.web.example.com', 'web');
        $event = ['teamId' => 'own', 'resourceType' => ApplicationPreview::class, 'resourceId' => 507, 'hostname' => 'a.example.com', 'successful' => true, 'credential' => 'Cloudflare', 'message' => 'Added <b>'];

        return [
            'nothing' => ['owner', []], 'unknown action' => ['owner', ['action' => 'x', 'key' => 'short', 'parts' => ['scheme' => 'ftp']]], 'missing preview' => ['owner', ['action' => 'poll', 'previewId' => 1]],
            'add' => ['owner', ['action' => 'add'] + $parts('New.example.com', '3000')], 'add as member' => ['member', ['action' => 'add'] + $parts('new.example.com')], 'add without a host' => ['owner', ['action' => 'add']], 'add a bad host' => ['owner', ['action' => 'add'] + $parts('a b')],
            'add twice' => ['owner', ['action' => 'add'] + $parts('a.example.com', '99')], 'add another port' => ['owner', ['action' => 'add'] + $parts('new.example.com', '99')], 'add another port anyway' => ['owner', ['action' => 'add', 'force' => true] + $parts('new.example.com', '99', 'http', '/p')],
            'generate' => ['owner', ['action' => 'generate']], 'generate without a domain' => ['owner', ['action' => 'generate'], [], ['fqdn' => null]],
            'update' => ['owner', ['action' => 'update', 'key' => $a] + $parts('c.example.com')], 'update the path' => ['owner', ['action' => 'update', 'key' => $b] + $parts('b.example.com', '4000', 'https', '/y')], 'remove the port' => ['owner', ['action' => 'update', 'key' => $b] + $parts('b.example.com', '', 'https', '/x')], 'update the port' => ['owner', ['action' => 'update', 'key' => $a] + $parts('a.example.com', '99')],
            'update a missing row' => ['owner', ['action' => 'update', 'key' => str_repeat('0', 64)] + $parts('c.example.com')], 'update a bad host' => ['owner', ['action' => 'update', 'key' => $a] + $parts('')],
            'regenerate' => ['owner', ['action' => 'regenerate'] + $parts('WWW.a.example.com')], 'remove' => ['owner', ['action' => 'remove', 'key' => $a]], 'remove a missing row' => ['owner', ['action' => 'remove', 'key' => str_repeat('0', 64)]], 'remove as member' => ['member', ['action' => 'remove', 'key' => $a]],
            'check' => ['owner', ['action' => 'check', 'key' => $a]], 'check all' => ['owner', ['action' => 'check']], 'poll' => ['owner', ['action' => 'poll', 'checking' => [$a, $b]]], 'poll as member' => ['member', ['action' => 'poll', 'checking' => [$a]]], 'poll as granted' => ['granted', ['action' => 'poll', 'checking' => [$a]]],
            'dns result' => ['owner', ['action' => 'dnsFinished', 'event' => $event]], 'dns failure' => ['owner', ['action' => 'dnsFinished', 'event' => ['successful' => false] + $event]], 'dns result as member' => ['member', ['action' => 'dnsFinished', 'event' => $event]],
            'dns result of another preview' => ['owner', ['action' => 'dnsFinished', 'event' => ['resourceId' => 508] + $event]], 'dns result of an application' => ['owner', ['action' => 'dnsFinished', 'event' => ['resourceType' => Application::class] + $event]], 'dns result of another team' => ['owner', ['action' => 'dnsFinished', 'event' => ['teamId' => 999] + $event]],
            'dns result without an event' => ['owner', ['action' => 'dnsFinished']], 'dns result with a bad payload' => ['owner', ['action' => 'dnsFinished', 'event' => ['payload' => 'x'] + $event]],
            'add to a service' => ['owner', ['action' => 'add', 'service' => 'api_v2'] + $parts('api.example.com', '8080'), $domains, $compose], 'add to a database' => ['owner', ['action' => 'add', 'service' => 'db'] + $parts('api.example.com'), $domains, $compose], 'add a port to a service' => ['owner', ['action' => 'add', 'service' => 'web'] + $parts('api.example.com', '9999'), $domains, $compose],
            'generate for a service' => ['owner', ['action' => 'generate', 'service' => 'web'], $domains, $compose], 'generate for the first service' => ['owner', ['action' => 'generate'], $domains, $compose], 'generate for a service without a domain' => ['owner', ['action' => 'generate', 'service' => 'api_v2'], $domains, $compose], 'generate for all services' => ['owner', ['action' => 'generate'], ['fqdn' => null, 'domain_port_overrides' => null, 'domain_dns_statuses' => null], $compose],
            'update a service' => ['owner', ['action' => 'update', 'key' => $web] + $parts('z.example.com', '3000'), $domains, $compose], 'remove from a service' => ['owner', ['action' => 'remove', 'key' => $web], $domains, $compose], 'remove without a readable file' => ['owner', ['action' => 'remove', 'key' => $web], $domains, ['docker_compose_raw' => "services: [\n"] + $compose],
        ];
    });
});
