<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Service;
use App\Models\Tag;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

/*
 * POST /deploy: resources by UUID or tag, previews, and the deployments that a new one replaces.
 */

$deployment = fn (Application $app, array $attributes = []): ApplicationDeploymentQueue => ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::forceCreate($attributes + [
    'application_id' => $app->id, 'application_name' => $app->name, 'server_id' => $app->destination->server->id, 'server_name' => $app->destination->server->name,
    'destination_id' => $app->destination_id, 'deployment_uuid' => 'dep-'.ApplicationDeploymentQueue::count(), 'commit' => 'older', 'status' => 'queued',
]));

return [
    'fixtures' => function (object $f): void {
        $key = PrivateKey::factory()->create(['team_id' => $f->team->id])->id;
        Server::query()->where('team_id', $f->team->id)->update(['private_key_id' => $key]);
        $f->server->settings->update(['concurrent_builds' => 100, 'deployment_queue_limit' => 100]);
        $yaml = "services:\n  web:\n    image: nginx:1.27\n  db:\n    image: postgres:16\n";
        foreach (['store-stack' => $f, 'other-stack' => $f->other] as $uuid => $owner) {
            $stack = Service::forceCreate($owner->location + ['uuid' => $uuid, 'name' => $uuid, 'server_id' => $owner->server->id, 'docker_compose_raw' => $yaml]);
            $stack->parse(isNew: true);
            foreach ([...$stack->applications()->get(), ...$stack->databases()->get()] as $part) {
                $part->forceFill(['uuid' => "$uuid-$part->name"])->saveQuietly();
            }
        }
        $f->stack = Service::whereUuid('store-stack')->sole();
        $f->image = Application::factory()->create($f->location + ['uuid' => 'store-image', 'name' => 'image', 'build_pack' => 'dockerimage', 'docker_registry_image_name' => 'nginx', 'docker_registry_image_tag' => 'latest', 'fqdn' => 'https://image.example.com']);
        $f->second = Application::factory()->create($f->location + ['uuid' => 'store-second', 'name' => 'second']);
        Fixtures::database($f, 'clickhouse');
        ApplicationPreview::forceCreate(['uuid' => 'store-preview', 'application_id' => $f->application->id, 'pull_request_id' => 7, 'pull_request_html_url' => 'https://example.com/7', 'git_type' => 'gitlab']);

        // This token passes the ability check of the route, but its scope grants only read access.
        $wildcard = $f->user->createToken('wildcard', ['*', 'read'], teamId: $f->team->id);
        $wildcard->accessToken->update(['scopes' => [['scope' => 'project', 'uuid' => $f->project->uuid]]]);
        $f->tokens['wildcard'] = $wildcard->plainTextToken;

        // $f->tag has an application, a hidden one for scopedResource, and a service. "bare" has nothing.
        $f->application->tags()->attach($f->tag);
        $f->second->tags()->attach($f->tag);
        $f->stack->tags()->attach($f->tag);
        $bare = Tag::create(['name' => 'bare', 'team_id' => $f->team->id]);
        // A row of another team with a tag of this one must not deploy.
        $f->other->application->tags()->attach($bare);
        Tag::create(['name' => '1.0', 'team_id' => $f->team->id])->applications()->attach($f->second);
        $f->other->application->tags()->attach($f->other->tag);
    },
    'run' => function (object $f, Calls $call) use ($deployment): void {
        $path = '/api/v1/deploy';
        $app = $f->application->refresh();
        $files = [['match' => 'readlink -f', 'stdout' => 'OK']];
        $idle = function (): void {
            ApplicationDeploymentQueue::query()->delete();
            DB::table('activity_log')->delete();
            foreach (['store-database', 'store-clickhouse'] as $uuid) {
                Cache::forget("database-operation-pending:$uuid");
            }
        };
        $call->outside(ssh: $files);

        // Go logs the reason of each 500.
        $call->mayLog('No space left on device', 'only an application has previews');

        // Parameters
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'member' => 403] as $role => $status) {
            $call('POST', $path, ['uuid' => $app->uuid], $status, $role);
        }
        foreach ([null, ['uuid' => ''], ['uuid' => '0'], ['uuid' => ','], ['tag' => ','], ['uuid' => 'a', 'tag' => 'b'], ['tag' => 'a', 'pr' => 1], ['uuid' => 'a', 'pr' => 2147483648],
            ['uuid' => 'a', 'pull_request_id' => '99999999999999999999'], ['uuid' => 'a', 'docker_tag' => 'v1'], ['uuid' => 'a', 'pr' => 1, 'docker_tag' => 'v1;id'], ['uuid' => 'a', 'pr' => 1, 'docker_tag' => '$TAG'],
            ['uuid' => 'a', 'pr' => 1, 'docker_tag' => str_repeat('a', 129)], ['tag' => 'a', 'docker_tag' => 'v1'], ['uuid' => 'a', 'cancel_previous' => 'all'], ['uuid' => 'a', 'cancel_previous' => null],
            ['uuid' => implode(',', range(1, 101))], ['tag' => implode(',', range(1, 101))]] as $body) {
            $call('POST', $path, $body, 400);
        }
        foreach ([['uuid' => 'missing'], ['uuid' => 'other-application,other-service,other-database,other-stack,other-stack-db'], ['tag' => 'missing'], ['tag' => 'other-tag'], ['uuid' => 5]] as $body) {
            $call('POST', $path, $body, 404);
        }

        // One UUID
        foreach (['root', 'deploy', 'granted', 'scoped', 'scopedResource', 'wildcard'] as $role) {
            $call('POST', $path, ['uuid' => $app->uuid], 200, $role);
            $idle();
        }
        foreach (['foreign', 'instance', 'scopedElsewhere'] as $role) {
            $call('POST', $path, ['uuid' => $app->uuid], 404, $role);
        }
        $call('POST', "$path?uuid=$app->uuid&force=true");
        $call('POST', "$path?uuid=$app->uuid&force=1", ['force' => false]);
        $call('POST', $path, ['uuid' => $app->uuid, 'pr' => 0, 'cancel_previous' => ' NONE ']);
        $idle();
        $all = 'store-second,store-application,,store-second,missing,other-application,store-database,store-clickhouse,store-stack,store-stack-db';
        $call('POST', $path, ['uuid' => $all], 200, 'wildcard');
        $call('POST', $path, ['uuid' => $all], 200, 'scopedResource');
        $idle();

        // Databases and services
        $call->outside(ssh: [['match' => 'docker inspect', 'stdout' => 'volume 0123abc'], ...$files]);
        $call('POST', $path, ['uuid' => $all], 200, 'deploy');
        $call('POST', $path, ['uuid' => $all], 200, 'granted');
        $idle();
        $call('POST', $path, ['uuid' => 'store-stack-db'], 200, 'root');
        $call('POST', $path, ['uuid' => 'store-stack-db'], 404, 'scopedElsewhere');
        $f->server->update(['user' => 'deployer']);
        $call('POST', $path, ['uuid' => 'store-stack']);
        $f->server->update(['user' => 'root']);
        $idle();
        $call->outside(ssh: [['match' => 'docker-compose.yml', 'exit_code' => 1, 'stderr' => 'No space left on device'], ...$files]);
        $call('POST', $path, ['uuid' => 'store-second,store-stack,store-database'], 500);
        $call->outside(ssh: $files);
        $idle();

        // Tags
        foreach (['deploy', 'granted', 'wildcard', 'scopedResource', 'scopedElsewhere'] as $role) {
            $call('POST', $path, ['tag' => 'store-tag,bare,missing,1.0,store-tag'], 200, $role);
            $idle();
        }
        $call('POST', $path, ['tag' => 'store-tag', 'force' => 'yes', 'cancel_previous' => 'queued']);
        $call('POST', $path, ['tag' => 'store-tag']);
        $call('POST', $path, ['tag' => 'store-tag'], 404, 'foreign');
        $idle();

        // Previews
        foreach ([['pr' => 7], ['pull_request_id' => '7'], ['pull_request_id' => null, 'pr' => 7], ['pr' => '7th'], ['pr' => 8], ['pr' => 7, 'docker_tag' => 'v1']] as $body) {
            $call('POST', $path, ['uuid' => $app->uuid] + $body, 200, 'deploy');
        }
        $idle();
        $call('POST', $path, ['uuid' => 'store-image', 'pr' => 3], 200, 'deploy');
        $call('POST', $path, ['uuid' => 'store-image', 'pr' => 3, 'docker_tag' => 'v1'], 200, 'deploy');
        $call('POST', $path, ['uuid' => 'store-image', 'pr' => 3, 'docker_tag' => 'v1'], 200, 'wildcard');
        $call('POST', $path, ['uuid' => 'store-image', 'pr' => 3, 'docker_tag' => ' v1 '], 200, 'granted');
        $call('POST', $path, ['uuid' => 'store-image', 'pr' => 3, 'docker_tag' => 'v1'], 200, 'deploy');
        $call('POST', $path, ['uuid' => 'store-image', 'pr' => 3, 'docker_tag' => 'v2'], 200, 'deploy');
        $call('POST', $path, ['uuid' => 'store-image', 'pr' => 3, 'docker_tag' => 'v2']);
        $call('POST', $path, ['uuid' => 'store-image', 'pr' => 3], 200, 'deploy');
        $call('POST', $path, ['uuid' => 'store-image', 'pr' => 3], 404, 'scopedElsewhere');
        $idle();
        foreach (['store-stack', 'store-database', 'store-stack-db'] as $uuid) {
            $call('POST', $path, ['uuid' => $uuid, 'pr' => 3], 500);
        }

        // Older deployments
        foreach (['none', 'queued', 'building'] as $cancel) {
            $deployment($app, ['status' => 'in_progress']);
            $deployment($app);
            $deployment($app, ['pull_request_id' => 7]);
            $deployment($app, ['status' => 'finished']);
            $deployment($app, ['is_webhook' => true, 'rollback' => true]);
            $deployment($f->second);
            $call('POST', $path, ['uuid' => $app->uuid, 'cancel_previous' => $cancel]);
            $idle();
            $deployment($app, ['status' => 'in_progress']);
            $deployment($app, ['status' => 'in_progress', 'pull_request_id' => 7, 'commit' => 'HEAD']);
            $call('POST', $path, ['uuid' => $app->uuid, 'pr' => 7, 'force' => true, 'cancel_previous' => $cancel]);
            $idle();
        }

        // A full queue ends the request, and keeps what it queued before
        $f->server->settings->update(['deployment_queue_limit' => 1, 'concurrent_builds' => 1]);
        $deployment($f->image, ['status' => 'in_progress']);
        $call('POST', $path, ['uuid' => 'store-second,store-application,store-database'], 429);
        $idle();
        $deployment($f->image, ['status' => 'in_progress']);
        $call('POST', $path, ['tag' => 'store-tag'], 429);
    },
];
