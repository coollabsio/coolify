<?php

use App\Enums\ApplicationDeploymentStatus;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Server;
use Illuminate\Support\Facades\DB;

const WEB_JSON = ['Accept' => 'application/json'];

/** A deployment of "app-shop" with visible, hidden and sensitive log lines. */
function webDeployment(string $uuid, string $status, array $row = []): ApplicationDeploymentQueue
{
    $app = Application::where('uuid', 'app-shop')->sole();
    // It runs on two servers, and Go deploys it only with an image name.
    DB::table('applications')->where('id', $app->id)->update(['docker_registry_image_name' => 'registry.example.com/shop']);
    $line = fn (int $order, string $output, array $more = []): array => ['command' => null, 'output' => $output, 'type' => 'stdout', 'timestamp' => "2026-05-01T10:00:0$order.123456Z", 'hidden' => false, 'batch' => 1, 'order' => $order, ...$more];
    $id = DB::table('application_deployment_queues')->insertGetId([
        'application_id' => (string) $app->id, 'deployment_uuid' => $uuid, 'status' => $status, 'commit' => str_repeat('ab', 20), 'commit_message' => 'Fix <b> the "shop"',
        'application_name' => $app->name, 'server_id' => $app->destination->server_id, 'server_name' => 'Node 10', 'destination_id' => (string) $app->destination_id,
        'logs' => json_encode([
            $line(1, 'Starting deployment of top-secret-value.'),
            $line(2, "first\nsecond <i>", ['type' => 'stderr']),
            $line(3, 'hidden output', ['hidden' => true, 'command' => 'docker build --secret top-secret-value']),
            $line(4, 'only for admins: hunter2', ['sensitive' => true]),
            $line(5, 'Password is s3cr3t-db'),
        ]),
        'created_at' => '2026-05-01 10:00:00', 'updated_at' => '2026-05-01 10:01:05', ...$row,
    ]);

    return ApplicationDeploymentQueue::findOrFail($id);
}

function webDeploymentLab(): void
{
    $app = Application::where('uuid', 'app-shop')->sole();
    foreach (['API_KEY' => 'top-secret-value', 'DB_PASSWORD' => 's3cr3t-db'] as $key => $value) {
        $app->environment_variables()->create(['key' => $key, 'value' => $value, 'is_preview' => false]);
    }
    webDeployment('done-1', 'finished', ['finished_at' => '2026-05-01 10:01:05', 'is_webhook' => true]);
    webDeployment('failed-1', 'failed', ['finished_at' => '2026-05-01 10:00:09', 'pull_request_id' => 7, 'git_type' => 'github']);
    webDeployment('running-1', 'in_progress', ['created_at' => now()->subMinutes(2)]);
    webDeployment('queued-1', 'queued', ['created_at' => now()->subMinute(), 'is_api' => true]);
}

const WEB_DEPLOYMENTS = '/project/project-shop/environment/env-production/application/app-shop/deployment';

describe('deployment pages', function () {
    it('have the same props for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            webDeploymentLab();
            DB::table('application_deployment_queues')->whereIn('status', ['queued', 'in_progress'])->delete();
            $browser->login($user);
            $browser->setCookie('coolify_ui_stack', 'svelte');
            foreach (['', '?pull_request_id=7', '?pull_request_id=7.0', '?pull_request_id=0', '?pull_request_id=x', '/done-1', '/failed-1', '/none'] as $path) {
                $browser->visit(WEB_DEPLOYMENTS.$path);
            }
        });
    })->with(['owner', 'member', 'granted', 'root', 'undecided', 'guarded']);

    it('answer a wrong place as PHP', function (string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path) {
            $browser->visit($path);
            $browser->login();
            $browser->setCookie('coolify_ui_stack', 'svelte');
            $browser->get($path);
            $browser->visit($path);
        });
    })->with([
        '/project/project-cars/environment/env-production/application/app-shop/deployment', '/project/none/environment/env-production/application/app-shop/deployment/x',
        '/project/project-shop/environment/env-staging/application/app-shop/deployment', '/project/project-shop/environment/none/application/app-shop/deployment/x',
        '/project/project-shop/environment/env-production/application/none/deployment',
    ]);
});

describe('deployments', function () {
    it('hide in the log what each user may not see', function (string $user, bool $debug) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $debug) {
            webDeploymentLab();
            DB::table('application_settings')->where('application_id', Application::where('uuid', 'app-shop')->value('id'))->update(['is_debug_enabled' => $debug]);
            $browser->login($user);
            foreach (['done-1', 'failed-1', 'running-1', 'queued-1', 'none'] as $uuid) {
                $browser->visit("/resources/deployments/app-shop/$uuid", WEB_JSON);
            }
            foreach ([[], ['withTimestamps' => false], ['search' => 'secret'], ['search' => str_repeat('x', 1001), 'withTimestamps' => 'maybe']] as $form) {
                $browser->post('/resources/deployments/app-shop/done-1/export', $form, WEB_JSON);
            }
            $browser->post('/resources/deployments/app-shop/done-1/download-all', [], WEB_JSON);
            $browser->visit('/resources/deployments/none/done-1', WEB_JSON);
        });
    })->with(['owner', 'member', 'granted', 'root', 'undecided'])->with(['debug' => true, 'no debug' => false]);

    it('list the history with filters', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            webDeploymentLab();
            DB::table('application_deployment_queues')->whereIn('status', ['queued', 'in_progress'])->update(['status' => 'cancelled-by-user', 'created_at' => '2026-05-03 12:30:00', 'finished_at' => '2026-05-03 12:34:56']);
            webDeployment('blocked-1', 'cancelled-by-user', ['scan_gate_result' => json_encode(['blocked' => true]), 'rollback' => true]);
            foreach (range(1, 12) as $i) {
                webDeployment("old-$i", 'finished', ['created_at' => "2026-04-01 10:00:0$i" > '2026-04-01 10:00:09' ? "2026-04-01 10:00:$i" : "2026-04-01 10:00:0$i", 'finished_at' => '2026-04-02 12:00:00', 'commit' => 'HEAD', 'commit_message' => null, 'is_mcp' => true]);
            }
            $browser->login($user);
            foreach (['', '?skip=10&take=10', '?take=500', '?sort=oldest', '?pull_request_id=7', '?search=OLD-1', '?search=100%25_', '?filters[]=finished&filters[]=webhook', '?filters[]=nope', '?filters[]=server:1', '?skip=-1&take=a&pull_request_id=0&sort=up&filters=x&search='.str_repeat('y', 256)] as $query) {
                $browser->visit("/resources/deployments/app-shop$query", WEB_JSON);
            }
        });
    })->with(['owner', 'member', 'granted', 'undecided']);

    it('list a running deployment', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            webDeployment('running-1', 'in_progress', ['created_at' => now()->subMinutes(2)]);
            webDeployment('queued-1', 'queued', ['created_at' => now()->subMinute()]);
            $browser->random(['duration'])->login();
            $browser->visit('/resources/deployments/app-shop', WEB_JSON);
        });
    });

    it('toggle the debug log', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            webDeploymentLab();
            $browser->login($user);
            $browser->post('/resources/deployments/app-shop/done-1/debug', [], WEB_JSON);
            $browser->post('/resources/deployments/app-shop/done-1/debug', [], WEB_JSON);
        });
    })->with(['owner', 'member', 'granted', 'root']);

    it('cancel', function (string $user, string $uuid) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $uuid) {
            webDeploymentLab();
            webServersWork();
            $browser->outside(ssh: [['match' => 'docker ps', 'stdout' => '', 'optional' => true]])->random(['timestamp'])->login($user);
            $browser->post("/resources/deployments/app-shop/$uuid/cancel", [], WEB_JSON);
        });
    })->with(['owner', 'member', 'granted'])->with(['running-1', 'queued-1', 'done-1']);

    it('cancel without the server', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            webDeploymentLab();
            DB::table('application_deployment_queues')->where('deployment_uuid', 'running-1')->update(['server_id' => Server::where('name', 'Foreign')->value('id')]);
            $browser->random(['timestamp'])->login();
            $browser->post('/resources/deployments/app-shop/running-1/cancel', [], WEB_JSON);
        });
    });

    it('start now', function (string $user, string $uuid) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $uuid) {
            webDeploymentLab();
            $browser->login($user);
            $browser->post("/resources/deployments/app-shop/$uuid/force-start", [], WEB_JSON);
        });
    })->with(['owner', 'member', 'granted'])->with(['running-1', 'queued-1']);

    it('deploy a blocked image anyway', function (string $user, array $gate, bool $newer = false, ?string $server = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $gate, $newer, $server) {
            webDeployment('blocked-1', ApplicationDeploymentStatus::FAILED->value, ['scan_gate_result' => json_encode($gate),
                ...($server ? ['server_id' => $id = Server::where('name', $server)->value('id'), 'destination_id' => DB::table('standalone_dockers')->where('server_id', $id)->value('id')] : [])]);
            if ($newer) {
                webDeployment('newer-1', 'finished');
            }
            $browser->random(['deployment_uuid', 'redirect'])->login($user);
            $browser->visit('/resources/deployments/app-shop/blocked-1', WEB_JSON);
            $browser->post('/resources/deployments/app-shop/blocked-1/deploy-anyway', [], WEB_JSON);
        });
    })->with([
        'owner' => ['owner', ['blocked' => true, 'action' => ['sentence' => 'Update <nginx> to 1.29.', 'button' => true], 'repo_digest' => 'nginx@sha256:'.str_repeat('a', 64)]],
        'member' => ['member', ['blocked' => true, 'action' => ['sentence' => 'Update <nginx> to 1.29.', 'button' => true]]],
        'not blocked' => ['owner', ['blocked' => false, 'error' => 'The scan failed.']],
        'newer deployment' => ['owner', ['blocked' => true, 'action' => ['sentence' => 'Update <nginx> to 1.29.', 'button' => true]], true],
        'additional server' => ['owner', ['blocked' => true, 'action' => ['sentence' => 'Update <nginx> to 1.29.', 'button' => true]], false, 'node 2'],
    ]);
});
