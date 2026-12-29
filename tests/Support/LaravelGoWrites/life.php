<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\EnvironmentVariable;
use App\Models\GithubApp;
use App\Models\Server;
use Tests\Support\LaravelGoWrites\Support\Calls;

/*
 * Start, restart, stop, deploy and cancel. The queue limits, duplicates, build servers and superseded deployments come
 * from bootstrap/helpers/applications.php.
 */

$deployment = fn (Application $app, array $attributes = []): ApplicationDeploymentQueue => ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::create($attributes + [
    'application_id' => $app->id, 'application_name' => $app->name, 'server_id' => $app->destination->server->id, 'server_name' => $app->destination->server->name,
    'destination_id' => $app->destination_id, 'deployment_uuid' => 'dep-'.$app->uuid.'-'.ApplicationDeploymentQueue::count(), 'commit' => 'HEAD', 'status' => 'in_progress',
]));

return [
    'fixtures' => function (object $f): void {
        $f->github = GithubApp::forceCreate(['uuid' => 'store-github', 'name' => 'github', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'team_id' => $f->team->id, 'is_public' => false, 'deployments' => 'write']);
        $f->builders = collect(['build-a', 'build-b'])->map(function (string $uuid) use ($f): Server {
            $server = Server::factory()->create(['uuid' => $uuid, 'team_id' => $f->team->id, 'name' => $uuid, 'ip' => '10.0.1.'.random_int(1, 200)]);
            $server->settings->update(['is_reachable' => true, 'is_usable' => true, 'is_build_server' => true, 'concurrent_builds' => 1]);

            return $server;
        });
        EnvironmentVariable::create(['key' => 'API_SECRET', 'value' => 'feature-branch-secret', 'resourceable_type' => Application::class, 'resourceable_id' => $f->application->id]);
    },
    'run' => function (object $f, Calls $call) use ($deployment): void {
        $app = $f->application->refresh();
        $path = "/api/v1/applications/$app->uuid";
        $idle = fn () => ApplicationDeploymentQueue::query()->delete();

        // Access
        foreach (['start', 'restart', 'stop'] as $action) {
            foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
                $call('POST', "$path/$action", null, $status, $role);
            }
            $call('POST', "/api/v1/applications/{$f->other->application->uuid}/$action", null, 404);
            $call('POST', "/api/v1/applications/missing/$action", null, 404);
        }

        // Stop
        foreach (['root', 'deploy', 'granted', 'scoped', 'scopedResource'] as $role) {
            $call('POST', "$path/stop", null, 200, $role);
        }
        $call('POST', "$path/stop?docker_cleanup=false");
        $call('POST', "$path/stop", ['docker_cleanup' => 'off']);

        // Start
        foreach (['root', 'deploy', 'granted', 'scoped', 'scopedResource'] as $role) {
            $call('POST', "$path/start", null, 200, $role);
            $call('POST', "$path/start", null, 200, $role);
            $idle();
        }
        $call('POST', "$path/start", ['force' => true]);
        $call('POST', "$path/start", ['force' => true]);
        $call('POST', "$path/start?instant_deploy=1");
        $call('POST', "$path/restart");
        $idle();
        $app->update(['git_commit_sha' => str_repeat('a', 40)]);
        $call('POST', "$path/start");
        $app->update(['git_commit_sha' => 'HEAD']);
        $call('POST', "$path/start");
        // A deployment that only cleans up does not deploy its commit anymore.
        ApplicationDeploymentQueue::query()->update(['finished_at' => now()]);
        $call('POST', "$path/start");
        $idle();

        // Limits
        $f->server->settings->update(['deployment_queue_limit' => 1, 'concurrent_builds' => 1]);
        $twin = Application::withoutEvents(fn () => Application::factory()->create($f->location + ['uuid' => 'store-twin', 'name' => 'twin']));
        $deployment($twin);
        $call('POST', "$path/start");
        $call('POST', "$path/restart", null, 429);
        $call('POST', "$path/start", ['instant_deploy' => true], 429);
        $idle();
        $f->server->settings->update(['deployment_queue_limit' => 25]);

        // Build servers. Only Go refuses a deployment without an image name.
        $app->update(['docker_registry_image_name' => 'registry.example.com/shop']);
        $app->settings->update(['is_build_server_enabled' => true]);
        $deployment($twin, ['build_server_id' => $f->builders[0]->id]);
        $call('POST', "$path/start");
        $call('POST', "$path/start", ['force' => true]);
        $idle();
        $deployment($twin, ['build_server_id' => $f->builders[0]->id]);
        $deployment($twin, ['build_server_id' => $f->builders[1]->id, 'pull_request_id' => 3]);
        $call('POST', "$path/start");
        $idle();
        $app->settings->update(['is_build_server_enabled' => false]);
        $app->update(['docker_registry_image_name' => null]);

        // GitHub shows the deployment
        $app->forceFill(['source_id' => $f->github->id, 'source_type' => GithubApp::class])->save();
        $call('POST', "$path/start");
        $idle();

        // A restart keeps the deployed commit until the source changes
        $app->refresh();
        $done = $deployment($app, ['status' => 'finished', 'commit' => str_repeat('b', 40)]);
        $call('POST', "$path/restart");
        ApplicationDeploymentQueue::query()->whereKeyNot($done->id)->delete();
        $done->update(['configuration_snapshot' => $app->deploymentConfigurationSnapshot()]);
        $call('POST', "$path/restart");
        $call('POST', "$path/restart");
        ApplicationDeploymentQueue::query()->whereKeyNot($done->id)->delete();
        $app->update(['install_command' => 'npm ci']);
        $call('POST', "$path/restart");
        ApplicationDeploymentQueue::query()->whereKeyNot($done->id)->delete();
        $app->update(['git_branch' => 'other']);
        $call('POST', "$path/restart");
        $idle();
    },
];
