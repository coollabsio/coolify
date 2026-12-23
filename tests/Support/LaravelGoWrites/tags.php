<?php

use App\Models\Application;
use App\Models\Tag;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

return [
    'fixtures' => function (object $f): void {
        foreach (array_diff(Fixtures::databaseKinds(), ['postgresql']) as $kind) {
            Fixtures::database($f, $kind);
        }
        // Another application keeps the tag when the first one loses it.
        $twin = Application::factory()->create($f->location + ['uuid' => 'store-twin', 'name' => 'twin']);
        $twin->tags()->attach($f->tag);
        $f->application->tags()->attach($f->tag);
    },
    'run' => function (object $f, Calls $call): void {
        $tag = "/api/v1/tags/{$f->tag->uuid}";
        $foreignTag = "/api/v1/tags/{$f->other->tag->uuid}";
        $change = ['name' => ' <b>New</b> Tag '];

        // Access
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403] as $role => $status) {
            $call('POST', '/api/v1/tags', $change, $status, $role);
            $call('PATCH', $tag, $change, $status, $role);
            $call('DELETE', $tag, null, $status, $role);
        }
        $call('PATCH', $tag, $change, 404, 'foreign');
        $call('DELETE', $tag, null, 404, 'foreign');
        $call('PATCH', $foreignTag, $change, 404);
        $call('DELETE', $foreignTag, null, 404);

        // Validation
        foreach ([[], ['name' => null], ['name' => 5], ['name' => ['a']], ['name' => 'a'], ['name' => str_repeat('ü', 256)], ['name' => '<i>a</i>'], ['name' => 'fine', 'team_id' => 0, 'x' => 1]] as $body) {
            $call('POST', '/api/v1/tags', $body, $body === [] ? 400 : 422);
            $call('PATCH', $tag, $body, $body === [] ? 400 : 422);
        }
        $call('POST', '/api/v1/tags', '{"name":', 400);
        $call('POST', '/api/v1/tags', null, 400);

        // Changes
        $uuid = $call('POST', '/api/v1/tags', $change, 201)['uuid'];
        $call('POST', '/api/v1/tags', ['name' => 'NEW TAG'], 409);
        $call('POST', '/api/v1/tags', ['name' => 'new tag'], 201, 'foreign');
        $call('PATCH', $tag, ['name' => 'new tag'], 409);
        $call('PATCH', $tag, ['name' => 'STORE-TAG']);
        $call('PATCH', $tag, ['name' => 'Größe "1" & 日本/2'], 200, 'write');
        $call('DELETE', "/api/v1/tags/$uuid", null, 403, 'write');
        $call('DELETE', "/api/v1/tags/$uuid");
        $call('DELETE', "/api/v1/tags/$uuid", null, 404);

        // Tags of resources
        foreach (['applications' => $f->application, 'databases' => $f->database, 'services' => $f->service] as $type => $resource) {
            $tags = "/api/v1/$type/$resource->uuid/tags";
            foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
                $call('POST', $tags, ['tag_name' => 'blue'], $status, $role);
                $call('DELETE', "$tags/{$f->tag->uuid}", null, $status, $role);
            }
            foreach ([['tag_name' => 'blue', 'tag_names' => ['red']], ['x' => 1], ['tag_name' => 5], ['tag_name' => ' '], ['tag_names' => []], ['tag_names' => 'red'], ['tag_names' => ['red', 5]], ['tag_names' => ['red', '<b>a</b>']], ['tag_name' => 'blue', 'x' => 1]] as $body) {
                $call('POST', $tags, $body, 422);
            }
            // A new name also makes a team tag, which needs access to the whole team.
            $call('POST', $tags, ['tag_name' => "$type only"], 403, 'granted');
            $call('POST', $tags, ['tag_name' => "$type only"], 403, 'scoped');
            $call('POST', $tags, ['tag_name' => $f->tag->fresh()->name], 201, 'granted');
            $call('POST', $tags, ['tag_name' => $f->tag->fresh()->name], 201, 'scoped');
            $call('POST', $tags, ['tag_names' => ["$type A", " <b>$type a</b>", 'Größe "1" & 日本/2']], 201, 'write');

            $new = Tag::query()->where(['team_id' => $f->team->id, 'name' => "$type a"])->sole()->uuid;
            $call('DELETE', "$tags/{$f->other->tag->uuid}", null, 404);
            $call('DELETE', "$tags/{$f->tag->uuid}", null, 200, 'scoped');
            $call('DELETE', "$tags/$new", null, 200, 'granted');
            $call('DELETE', "$tags/$new", null, 404);
        }
        $call('POST', '/api/v1/applications/missing/tags', ['tag_name' => 'blue'], 404);
        foreach (array_diff(Fixtures::databaseKinds(), ['postgresql']) as $kind) {
            $call('POST', "/api/v1/databases/store-$kind/tags", ['tag_name' => $kind], 201);
        }
    },
];
