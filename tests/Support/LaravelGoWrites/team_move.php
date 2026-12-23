<?php

use App\Models\Environment;
use App\Models\EnvironmentConfigLink;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

return [
    'fixtures' => function (object $f): void {
        $f->staging = Environment::factory()->create(['uuid' => 'store-staging', 'name' => 'staging', 'project_id' => $f->project->id]);
        $f->far = $f->elsewhere->environments()->sole();
        $f->far->forceFill(['uuid' => 'elsewhere-environment'])->save();
        foreach (Fixtures::databaseKinds() as $kind) {
            Fixtures::database($f, $kind);
        }
        // Both need a variable of the project.
        $f->application->environment_variables()->create(['key' => 'TOKEN', 'value' => '{{ project.TOKEN }}']);
        $f->service->update(['docker_compose_raw' => "services:\n  web:\n    image: nginx\n    environment:\n      - TOKEN={{project.TOKEN}}\n"]);
        $token = function (string $role, array $abilities, array $scopes) use ($f): void {
            $token = $f->user->createToken($role, $abilities, teamId: $f->team->id);
            $token->accessToken->update(['scopes' => $scopes]);
            $f->tokens[$role] = $token->plainTextToken;
        };
        $write = ['read', 'write'];
        $token('both', $write, [['scope' => 'project', 'uuid' => 'store-project'], ['scope' => 'project', 'uuid' => 'store-elsewhere']]);
        $token('intoEnvironment', [...$write, 'read:sensitive'], [['scope' => 'project', 'uuid' => 'store-project'], ['scope' => 'environment', 'uuid' => 'elsewhere-environment']]);
        $token('oneEnvironment', $write, [['scope' => 'environment', 'uuid' => 'store-environment']]);
    },
    'run' => function (object $f, Calls $call): void {
        $to = fn (string $uuid): array => ['environment_uuid' => $uuid];
        foreach (['application', 'database', 'service'] as $kind) {
            $url = "/api/v1/{$kind}s/store-$kind/move";
            $staging = $to('store-staging');
            foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'instance' => 404, 'scopedElsewhere' => 404] as $role => $status) {
                $call('POST', $url, $staging, $status, $role);
            }
            $call('POST', $url, $staging, 404, 'scopedResource');
            $call('POST', "/api/v1/{$kind}s/other-$kind/move", $staging, 404);
            $call('POST', "/api/v1/{$kind}s/missing/move", $staging, 404);
            $call('POST', $url, $staging, 404, 'oneEnvironment');

            foreach ([null, [], $to(''), ['environment_uuid' => null], ['environment_uuid' => 5], ['environment_uuid' => ['a']], $staging + ['name' => 'x', 'project_uuid' => 'store-project'], ['name' => 'x'], '["a"]', '{"environment_uuid"', '"text"'] as $body) {
                $call('POST', $url, $body, 422);
            }
            $call('POST', $url, $to('missing'), 404);
            $call('POST', $url, $to('other-environment'), 404);
            $call('POST', $url, $to('store-environment'), 400);
            $call('POST', $url, $staging + ['uuid' => 'missing'], 404);
            $call('POST', $url, $staging + ['uuid' => "store-$kind"], 422);
            $call('POST', $url, $to('elsewhere-environment'), 404, 'scoped');

            // The token cannot read the variables of the other project, only those of the environment.
            $call('POST', $url, $staging, 200, 'both');
            $call('POST', $url, $to('elsewhere-environment'), $kind === 'database' ? 200 : 422, 'intoEnvironment');
            $call('POST', $url, $to('store-environment'), 200, 'both');
            $call('POST', "$url?environment_uuid=elsewhere-environment", null, 200, 'both');
            $call('POST', $url, $to('store-environment'), 200, 'root');
            $call('POST', $url, $staging, 200, 'granted');
            $call('POST', $url, $to('store-environment'), 200, 'write');
        }
        foreach (Fixtures::databaseKinds() as $kind) {
            $call('POST', "/api/v1/databases/store-$kind/move", $to('elsewhere-environment'));
        }

        // coolify.json manages the resource.
        $link = new EnvironmentConfigLink;
        $link->forceFill(['uuid' => 'store-link', 'environment_id' => $f->environment->id, 'mode' => 'api'])->save();
        $f->database->refresh()->forceFill(['config_key' => 'db'])->saveQuietly();
        $call('POST', '/api/v1/databases/store-database/move', $to('store-staging'), 403);
        $link->forceFill(['suspended_at' => now()])->save();
        $call('POST', '/api/v1/databases/store-database/move', $to('store-staging'));
    },
];
