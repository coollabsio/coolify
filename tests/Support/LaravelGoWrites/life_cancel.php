<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\EnvironmentVariable;
use App\Models\GithubApp;
use App\Models\PrivateKey;
use App\Models\Server;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Calls;

/*
 * Cancel a deployment, remove its helper container and start the ones that wait.
 */

return [
    'fixtures' => function (object $f): void {
        $f->github = GithubApp::forceCreate(['uuid' => 'store-github', 'name' => 'github', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'team_id' => $f->team->id, 'is_public' => false, 'deployments' => 'write']);
        $key = PrivateKey::factory()->create(['uuid' => 'store-key', 'team_id' => $f->team->id]);
        $f->server->update(['private_key_id' => $key->id]);
        $f->builder = Server::factory()->create(['uuid' => 'store-builder', 'team_id' => $f->team->id, 'name' => 'builder', 'ip' => '10.0.0.9', 'user' => 'deployer', 'private_key_id' => $key->id]);
        $f->builder->settings->update(['is_reachable' => true, 'is_usable' => true, 'is_build_server' => true]);
        EnvironmentVariable::create(['key' => 'API_SECRET', 'value' => 'Deployment', 'resourceable_type' => Application::class, 'resourceable_id' => $f->application->id]);
    },
    'run' => function (object $f, Calls $call): void {
        $app = $f->application;
        $deployment = function (string $uuid, array $attributes = [], ?Application $of = null) use ($app): string {
            $of ??= $app;
            ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::create($attributes + [
                'application_id' => $of->id, 'application_name' => $of->name, 'server_id' => $of->destination->server->id, 'destination_id' => $of->destination_id,
                'deployment_uuid' => $uuid, 'commit' => 'HEAD', 'status' => 'in_progress', 'current_process_id' => '4711',
            ]));

            return "/api/v1/deployments/$uuid/cancel";
        };
        // An intended difference: PHP writes a second audit event, and $job is its second update of GitHub. The case go_rules checks the event of Go.
        $cancel = function (string $path, string $role = 'root', string ...$job) use ($call): void {
            $call->differs('rows.audit_events', ...$job);
            $call('POST', $path, null, 200, $role);
            DB::table('audit_events')->delete();
        };
        $running = [['match' => 'docker ps', 'stdout' => 'dep']];

        // Access
        $path = $deployment('dep-access');
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
            $call('POST', $path, null, $status, $role);
        }
        $call('POST', $deployment('dep-foreign', [], $f->other->application), null, 404);
        $call('POST', '/api/v1/deployments/missing/cancel', null, 404);
        $call('POST', $deployment('dep-lost', ['application_id' => 999999]), null, 404);
        foreach (['root', 'deploy', 'granted', 'scoped', 'scopedResource'] as $role) {
            $cancel($deployment("dep-$role"), $role);
        }
        foreach (['finished', 'failed', 'cancelled-by-user'] as $status) {
            $call('POST', $deployment("dep-$status", ['status' => $status]), null, 400);
        }
        ApplicationDeploymentQueue::query()->delete();

        // Containers on the build server and the deployment server
        $call->outside($running);
        $cancel($deployment('dep-running'));
        $cancel($deployment('dep-build', ['build_server_id' => $f->builder->id, 'pull_request_id' => 4]));
        $cancel($deployment('dep-same', ['build_server_id' => $f->server->id]));
        $cancel($deployment('dep-other-team', ['build_server_id' => $f->other->server->id]));
        $app->update(['build_pack' => 'railpack']);
        $cancel($deployment('dep-railpack', ['build_server_id' => $f->builder->id]));
        $app->update(['build_pack' => 'nixpacks']);
        $call->mayLog('cannot clean up cancelled deployment', 'the stored log cannot be decoded');
        $call->outside([['match' => 'docker ps', 'exit_code' => 1, 'stderr' => 'no docker']]);
        $cancel($deployment('dep-error'));
        $call->outside([['match' => 'docker ps', 'stdout' => 'dep'], ['match' => 'docker rm', 'host' => '10.0.0.9', 'exit_code' => 1, 'stderr' => 'no']]);
        $cancel($deployment('dep-half', ['build_server_id' => $f->builder->id]));

        // Logs, GitHub and the next deployments
        $call->outside($running);
        $cancel($deployment('dep-logs', ['logs' => json_encode([['command' => null, 'output' => 'first', 'type' => 'stdout', 'timestamp' => 'x', 'hidden' => false, 'batch' => 1, 'order' => 1]])]));
        $cancel($deployment('dep-broken-logs', ['logs' => 'broken']));
        $app->forceFill(['source_id' => $f->github->id, 'source_type' => GithubApp::class])->saveQuietly();
        $cancel($deployment('dep-github'), 'root', 'jobs.1');
        $deployment('dep-next', ['status' => 'queued']);
        $deployment('dep-later', ['status' => 'queued', 'pull_request_id' => 9]);
        $cancel($deployment('dep-current'), 'root', 'jobs.5');
        $cancel($deployment('dep-queued', ['status' => 'queued', 'pull_request_id' => 12]), 'root', 'jobs.1');

        // In the trash
        $app->deleteQuietly();
        $cancel($deployment('dep-trash'), 'root', 'jobs.1');
        $call('POST', $deployment('dep-trash-scoped'), null, 404, 'scopedElsewhere');
        $cancel($deployment('dep-trash-granted'), 'scoped', 'jobs.1');
    },
];
