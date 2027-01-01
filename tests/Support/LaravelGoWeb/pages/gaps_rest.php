<?php

use App\Enums\ApplicationDeploymentStatus;
use App\Models\Application;
use App\Models\Service;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoStubs\Vault;

foreach (['account', 'account_team', 'account_sources', 'deployments', 'deployments_sections', 'deployments_service', 'serverops', 'serverops-proxy', 'serverops-security', 'data-volume-backups'] as $page) {
    require_once __DIR__."/$page.php";
}

/** Links Doppler and Vault to a resource, with one variable for each. */
function gapsSecrets(LaravelGoWebLab $lab, string $model, string $uuid): void
{
    $resource = $model::where('uuid', $uuid)->sole();
    Vault::link($resource, $lab->ids['teams']['bakery']);
    Vault::variables($resource, ['REMOTE' => '{{vault.TOKEN}}', 'OPS' => 'a-{{vault.ops.TOKEN}}']);
}

/** The answer of Doppler, after which PHP does not ask the other secret manager. */
function gapsRefusal(): array
{
    return array_slice(Vault::refusal(), 0, 1);
}

/** PHP shows an exception with its file or its SQL. Go gives a clear text at the same place of the last answer. */
function gapsClearer(LaravelGoWebBrowser $browser, string $php, string $go): void
{
    $body = json_decode(json_encode(array_pop($browser->log)), true);
    $place = collect(['body.toasts.0.2', 'body.toasts.0.description', 'body.toast.description'])->first(fn (string $place): bool => data_get($body, $place) !== null);
    expect($place === null ? '' : data_get($body, $place))->toContain($browser->runtime === 'php' ? $php : $go);
    data_set($body, $place, '<text>');
    $browser->log[] = $body;
}

describe('gaps of deployments', function () {
    it('hides the values of a secret manager in the log', function (string $user, bool $works) {
        $seen = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $works): string {
            webDeploymentLab();
            DB::table('application_deployment_queues')->where('status', 'in_progress')->delete();
            gapsSecrets($lab, Application::class, 'app-shop');
            DB::table('application_deployment_queues')->update(['logs' => json_encode([
                ['command' => null, 'output' => 'token remote-secret-one and a-ops-secret-two', 'type' => 'stdout', 'timestamp' => '2026-05-01T10:00:01.123456Z', 'hidden' => false, 'batch' => 1, 'order' => 1],
            ])]);
            $browser->outside(http: $works ? Vault::replies() : gapsRefusal())->login($user);
            foreach (['done-1', 'failed-1'] as $uuid) {
                $browser->visit("/resources/deployments/app-shop/$uuid", WEB_JSON);
            }
            $browser->visit(WEB_DEPLOYMENTS.'/done-1');
            $browser->post('/resources/deployments/app-shop/done-1/export', [], WEB_JSON);

            return $browser->post('/resources/deployments/app-shop/done-1/download-all', [], WEB_JSON)->body;
        });
        expect(json_decode($seen, true))->toBe($user === 'member' ? ['message' => '']
            : ['logs' => '2026-May-01 10:00:01 token '.($works ? '<REDACTED> and <REDACTED>' : 'remote-secret-one and a-ops-secret-two')]);
    })->with(['owner', 'member'])->with(['answers' => true, 'refuses' => false]);

    it('hides the values of a secret manager in the proxy log of a service database', function (string $user, string $action, bool $works) {
        $seen = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $action, $works): string {
            webStack(database: ['is_public' => true, 'public_port' => 5433]);
            webServersWork();
            gapsSecrets($lab, Service::class, 'service-shop');
            $browser->outside([['match' => 'docker logs', 'stdout' => '2026-05-01T10:00:00.000000000Z remote-secret-one a-ops-secret-two']], $works ? Vault::replies() : gapsRefusal())->login($user);

            return $browser->post(WEB_SERVICE."/configuration/stack/part-db/proxy-logs/$action", [], WEB_JSON)->body;
        });
        expect(str_contains($seen, 'secret-one'))->toBe(! $works && $user === 'owner');
    })->with(['owner', 'undecided'])->with(['copy', 'download'])->with(['answers' => true, 'refuses' => false]);

    it('shows a blocked image without a stored action', function (string $user, bool $scanned) {
        $seen = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $scanned): object {
            webDeployment('blocked-1', ApplicationDeploymentStatus::FAILED->value, ['scan_gate_result' => json_encode(['blocked' => true])]);
            $scanned && composeBlockedScans(DB::table('application_deployment_queues')->where('deployment_uuid', 'blocked-1')->value('id'));
            $browser->login($user);

            return $browser->visit('/resources/deployments/app-shop/blocked-1', WEB_JSON);
        });
        $scanned ? expect($seen->status)->toBe(200)->and($seen->body)->toContain('Update to 1.28.') : expect($seen->status)->toBe(200)->and($seen->body)->not->toContain('Update to');
    })->with(['owner', 'member'])->with(['scanned' => true, 'not scanned' => false]);

    it('deploys a blocked image again when its network is gone', function () {
        $seen = inBothRuntimes(function (LaravelGoWebBrowser $browser): array {
            webDeployment('blocked-1', ApplicationDeploymentStatus::FAILED->value, ['scan_gate_result' => json_encode(['blocked' => true, 'action' => ['sentence' => 'Update.', 'button' => true]]), 'destination_id' => '9999']);
            DB::table('applications')->where('uuid', 'app-shop')->update(['docker_registry_image_name' => 'registry.example.com/shop']); // It runs on two servers.
            $browser->random(['deployment_uuid', 'redirect'])->login();
            $reply = $browser->post('/resources/deployments/app-shop/blocked-1/deploy-anyway', [], WEB_JSON);

            return [$reply->status, DB::table('application_deployment_queues')->where('deployment_uuid', '<>', 'blocked-1')->value('destination_id') === (string) Application::where('uuid', 'app-shop')->value('destination_id')];
        });
        expect($seen)->toBe([200, true]);
    });

    it('shows the servers when a part of an additional server is gone', function (string $gone, int $status) {
        $seen = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($gone, $status): int {
            webServersWork();
            $browser->login();
            $gone === 'network' ? DB::table('standalone_dockers')->where('id', webNetwork('node 2'))->delete() : DB::table('servers')->where('name', $gone)->update(['deleted_at' => now()]);
            $browser->onlyRefusals($status >= 400);
            $reply = $browser->visit(WEB_APP.'/scaling');
            $status >= 400 && $browser->log = [];

            return $reply->status;
        });
        expect($seen)->toBe($status);
    })->with([['network', 200], ['node 2', 500]]);
});

describe('gaps of broken forms', function () {
    it('refuses a proxy form without a file', function (mixed $file) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($file) {
            $uuid = serverOpsServer();
            $browser->onlyRefusals()->login();
            serverOpsPost($browser, "/server/$uuid/proxy/save", ['generateExactLabels' => false, 'proxySettings' => $file]);
            gapsClearer($browser, 'must be of type string, null given', 'The proxy configuration is required.');
        });
    })->with([[null], [''], [['x']]]);

    it('refuses a CA certificate that is damaged', function (string $text) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($text) {
            $uuid = serverOpsServer();
            serverOpsAuthority($uuid);
            $browser->onlyRefusals()->login();
            serverOpsPost($browser, "/server/$uuid/ca-certificate", ['password' => LARAVEL_GO_WEB_PASSWORD, 'certificateContent' => $text]);
        });
    })->with(["-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----", "-----BEGIN CERTIFICATE-----\nnot base64\n-----END CERTIFICATE-----", "-----BEGIN CERTIFICATE-----\nAAAA"]);

    it('refuses a type for a database that is not a part of a service', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->onlyRefusals()->login();
            dataPost($browser, '/resources/backups/database/postgres-shop/custom-type', ['custom_type' => 'mysql']);
            gapsClearer($browser, 'custom_type', 'Only a database of a service can have a custom type.');
        });
    });

    it('refuses the shared checkbox of a GitLab App without a value', function (array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($form) {
            $page = sourceApp($lab, 'gitlab', sourceConnected('gitlab', []));
            $browser->onlyRefusals()->login();
            $browser->post("$page/system-wide", $form, ['Content-Type' => 'application/json', ...ACCOUNT_JSON]);
        });
    })->with([[[]], [['isSystemWide' => null]], [['isSystemWide' => '']]]);
});
