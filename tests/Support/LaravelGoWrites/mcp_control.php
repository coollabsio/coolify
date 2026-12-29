<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\EnvironmentVariable;
use App\Models\PrivateKey;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Support\DatabaseOperationReservation;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;
use Tests\Support\LaravelGoWrites\Support\Mcp;

/*
 * The MCP tools control, deploy and cancel_deployment.
 */
return [
    'fixtures' => function (object $f): void {
        Mcp::fixtures($f);
        $f->server->update(['private_key_id' => PrivateKey::factory()->create(['uuid' => 'store-key', 'team_id' => $f->team->id])->id]);
        EnvironmentVariable::create(['key' => 'API_SECRET', 'value' => 'Deployment', 'resourceable_type' => Application::class, 'resourceable_id' => $f->application->id]);
        foreach ([ServiceApplication::class => 'store-part', ServiceDatabase::class => 'store-part-db'] as $class => $uuid) {
            $class::forceCreate(['uuid' => $uuid, 'name' => $uuid, 'service_id' => $f->service->id, 'status' => 'running:healthy']);
        }
        $f->service->update(['docker_compose_raw' => "services:\n  store-part:\n    image: nginx", 'docker_compose' => "services:\n  store-part:\n    image: nginx"]);
        Fixtures::database($f, 'mysql', ['uuid' => 'store-mysql', 'name' => 'mysql', 'status' => 'exited']);
        $f->application->tags()->attach($f->tag->id);
        $f->database->tags()->attach($f->tag->id);
    },
    'run' => function (object $f, Calls $call): void {
        $mcp = new Mcp($call);
        $call->random(['deployment_uuid']);
        $deployment = fn (string $uuid, string $status = 'in_progress', ?int $app = null) => ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::create([
            'application_id' => $app ?? $f->application->id, 'application_name' => 'store application', 'server_id' => $f->server->id, 'destination_id' => $f->destination->id,
            'deployment_uuid' => $uuid, 'commit' => 'HEAD', 'status' => $status, 'current_process_id' => '4711',
        ]));
        $idle = function () use ($f): void {
            ApplicationDeploymentQueue::query()->delete();
            Cache::forget(DatabaseOperationReservation::key($f->database->uuid));
        };
        $resources = ['application' => 'store-application', 'database' => 'store-database', 'service' => 'store-service'];

        // Refused
        foreach (['control', 'deploy', 'cancel_deployment'] as $tool) {
            foreach (['read', 'write'] as $role) {
                $mcp->rpc('tools/call', ['name' => $tool, 'arguments' => ['uuid' => 'store-application']], 400, $role);
            }
        }
        $mcp->error('control', [], 'resource must be');
        $mcp->error('control', ['resource' => ['application']], 'resource must be');
        $mcp->error('control', ['resource' => 'application', 'action' => 'delete'], 'action must be');
        $mcp->error('control', ['resource' => 'application', 'action' => 'start'], 'uuid argument is required.');
        foreach ($resources as $resource => $uuid) {
            foreach (['start', 'restart', 'stop'] as $action) {
                foreach (['foreign', 'scopedElsewhere'] as $role) {
                    $mcp->error('control', ['resource' => $resource, 'action' => $action, 'uuid' => $uuid, 'confirm' => true], 'not found', $role);
                }
            }
            foreach ([null, false, 'no', 0, [true]] as $confirm) {
                $mcp->error('control', ['resource' => $resource, 'action' => 'stop', 'uuid' => $uuid, 'confirm' => $confirm], 'requires confirm=true');
            }
        }

        // Accepted. Go shares the stop rules of the API and the pages with MCP: it refuses to stop a resource that is
        // stopped already, and its stop jobs carry the options of the shared code.
        foreach ($resources as $resource => $uuid) {
            foreach (['stop', 'start', 'restart'] as $action) {
                foreach (['root', 'deploy', 'granted', 'scoped', 'server'] as $role) {
                    if ($resource === 'database' && $action === 'stop') {
                        $call->differs('body.result.content.0.text', 'jobs');
                    }
                    if ($resource === 'service' && $action === 'stop') {
                        $call->differs('jobs.0.args');
                    }
                    $mcp->ok('control', ['resource' => $resource, 'action' => $action, 'uuid' => $uuid, 'confirm' => 'true'], $role);
                    $idle();
                }
            }
        }
        $mcp->ok('control', ['resource' => 'application', 'action' => 'start', 'uuid' => 'store-application'], 'scopedResource');
        $mcp->ok('control', ['resource' => 'application', 'action' => 'start', 'uuid' => 'store-application']); // The same deployment is queued already.
        $idle();
        $f->server->settings->update(['deployment_queue_limit' => 1, 'concurrent_builds' => 1]);
        $twin = Application::withoutEvents(fn () => Application::factory()->create($f->location + ['uuid' => 'store-twin', 'name' => 'twin']));
        $deployment('store-running', app: $twin->id);
        $mcp->ok('control', ['resource' => 'application', 'action' => 'start', 'uuid' => 'store-application']);
        $mcp->ok('control', ['resource' => 'application', 'action' => 'restart', 'uuid' => 'store-application']);
        $mcp->ok('deploy', ['uuid' => 'store-application', 'force' => true]);
        $idle();
        $f->server->settings->update(['deployment_queue_limit' => 25]);
        $f->database->update(['status' => 'running:healthy']);
        ServiceApplication::query()->update(['status' => 'exited']);
        ServiceDatabase::query()->update(['status' => 'exited']);
        $mcp->ok('control', ['resource' => 'database', 'action' => 'start', 'uuid' => 'store-database']);
        $mcp->ok('control', ['resource' => 'service', 'action' => 'start', 'uuid' => 'store-service']);
        DB::table('activity_log')->insert(['log_name' => 'default', 'description' => '[]', 'properties' => json_encode(['type_uuid' => 'store-service', 'status' => 'in_progress']), 'created_at' => now(), 'updated_at' => now()]);
        foreach (['start', 'restart'] as $action) {
            $mcp->error('control', ['resource' => 'service', 'action' => $action, 'uuid' => 'store-service'], 'There is a deployment in progress.');
        }
        DB::table('activity_log')->delete();
        $mcp->ok('control', ['resource' => 'database', 'action' => 'restart', 'uuid' => 'store-mysql']);
        $mcp->error('control', ['resource' => 'database', 'action' => 'start', 'uuid' => 'store-mysql'], 'in progress');

        // One container of a service
        foreach (['service_application' => 'store-part', 'service_database' => 'store-part-db'] as $resource => $uuid) {
            $one = ['resource' => $resource, 'uuid' => $uuid, 'confirm' => true];
            $mcp->error('control', $one + ['action' => 'start'], "service_uuid argument is required for $resource.");
            $mcp->error('control', $one + ['action' => 'start', 'service_uuid' => 'a/b'], 'service_uuid is missing or has invalid characters.');
            $mcp->error('control', $one + ['action' => 'start', 'service_uuid' => 'other-service'], 'not found');
            $mcp->error('control', $one + ['action' => 'start', 'service_uuid' => 'store-service'], 'not found', 'foreign');
            $mcp->error('control', ['confirm' => false, 'action' => 'stop', 'service_uuid' => 'store-service'] + $one, 'requires confirm=true');
            foreach (['stop', 'start', 'restart'] as $action) {
                $mcp->ok('control', $one + ['action' => $action, 'service_uuid' => 'store-service']);
                $mcp->ok('control', $one + ['action' => $action, 'service_uuid' => 'store-service'], 'granted');
            }
        }

        // Deploy
        $mcp->error('deploy', [], 'Give exactly one of uuid or tag.');
        $mcp->error('deploy', ['uuid' => 'store-application', 'tag' => 'x'], 'Give exactly one of uuid or tag.');
        $mcp->error('deploy', ['uuid' => 5], 'uuid argument is required.');
        $mcp->error('deploy', ['uuid' => 'store-application', 'cancel_previous' => 'all'], 'cancel_previous must be one of');
        foreach (['store-application' => 'foreign', 'other-application' => 'root', 'store-database' => 'root'] as $uuid => $role) {
            $mcp->error('deploy', ['uuid' => $uuid], 'not found', $role);
        }
        foreach ([-1, 2147483648] as $number) {
            $mcp->error('deploy', ['uuid' => 'store-application', 'pull_request_id' => $number], 'pull_request_id must be between');
        }
        foreach (['root', 'deploy', 'granted', 'scoped', 'scopedResource'] as $role) {
            $mcp->ok('deploy', ['uuid' => 'store-application'], $role);
            $idle();
        }
        $call->mayLog('No query results for model');
        $mcp->error('deploy', ['uuid' => 'store-application', 'pull_request_id' => 8], 'An internal server error occurred.');
        $call->mayLog();
        ApplicationPreview::withoutEvents(fn () => ApplicationPreview::forceCreate(['uuid' => 'preview-7', 'application_id' => $f->application->id, 'pull_request_id' => 7, 'pull_request_html_url' => 'https://github.com/x/y/pull/7', 'fqdn' => 'https://7.example.com']));
        $mcp->ok('deploy', ['uuid' => 'store-application', 'force' => 'yes', 'pull_request_id' => '7']);
        $mcp->ok('deploy', ['uuid' => 'store-application', 'force' => 'maybe', 'pull_request_id' => 'x']);
        $mcp->ok('deploy', ['uuid' => 'store-application']);
        $deployment('store-queued', 'queued');
        $mcp->ok('deploy', ['uuid' => 'store-application', 'force' => true, 'cancel_previous' => ' QUEUED ']);
        $deployment('store-building');
        $mcp->ok('deploy', ['uuid' => 'store-application', 'force' => true, 'cancel_previous' => 'building']);
        $idle();
        $mcp->error('deploy', ['tag' => ['x']], 'tag must be a string.');
        $mcp->error('deploy', ['tag' => $f->tag->name, 'pull_request_id' => 1], 'pull_request_id cannot be used with tag.');
        $mcp->error('deploy', ['tag' => $f->tag->name], 'requires confirm=true');
        $mcp->error('deploy', ['tag' => 'unknown', 'confirm' => true], 'No resources found');
        $mcp->ok('deploy', ['tag' => $f->tag->name, 'confirm' => true, 'force' => true]);
        $idle();

        // Cancel
        $mcp->error('cancel_deployment', [], 'argument is required.');
        $mcp->error('cancel_deployment', ['uuid' => 'missing', 'confirm' => true], 'not found');
        $deployment('store-cancel');
        foreach (['foreign', 'scopedElsewhere'] as $role) {
            $mcp->error('cancel_deployment', ['uuid' => 'store-cancel'], 'not found', $role);
        }
        $call->outside([['match' => 'docker ps', 'stdout' => 'store-cancel']]);
        // An intended difference: PHP writes a second audit event of the changed deployment.
        $call->differs('rows.audit_events');
        $mcp->ok('cancel_deployment', ['uuid' => 'store-cancel']);
        DB::table('audit_events')->delete();
        $deployment('store-cancel-granted', 'queued');
        $call->differs('rows.audit_events');
        $mcp->ok('cancel_deployment', ['uuid' => 'store-cancel-granted', 'confirm' => true], 'granted');
        DB::table('audit_events')->delete();
        $deployment('store-finished', 'finished');
        $mcp->error('cancel_deployment', ['uuid' => 'store-finished', 'confirm' => true], 'cannot be cancelled');
        $deployment('other-deployment', app: $f->other->application->id);
        $mcp->error('cancel_deployment', ['uuid' => 'other-deployment', 'confirm' => true], 'not found');
    },
];
