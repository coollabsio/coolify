<?php

return static function (object $f, Closure $get): void {
    $id = $f->team->id;
    $get("/api/v1/teams/$id", 200)->assertJsonPath('id', $id)->assertJsonMissingPath('custom_server_limit');
    $get("/api/v1/teams/$id", 404, 'foreign');
    $get("/api/v1/teams/$id", 401, 'anonymous');
    $get("/api/v1/teams/$id", 403, 'write');
    $get("/api/v1/teams/$id/members", 404, 'foreign');
    $get('/api/v1/team/members', 403, 'deploy');

    $f->member->forceFill(['two_factor_confirmed_at' => '2025-11-02 04:10:00'])->save();
    foreach (['team/members', 'teams/current/members', "teams/$id/members"] as $path) {
        $get("/api/v1/$path", 200)
            ->assertJsonCount(2)
            ->assertJsonFragment(['id' => $f->member->id])
            ->assertJsonStructure(['*' => ['force_password_reset', 'two_factor_confirmed_at']])
            ->assertJsonMissingPath('0.pivot');
        $get("/api/v1/$path", 200, 'member')
            ->assertJsonCount(2)
            ->assertJsonMissingPath('0.force_password_reset')
            ->assertJsonMissingPath('0.two_factor_confirmed_at')
            ->assertJsonMissingPath('0.password');
    }

    foreach (['applications' => $f->application, 'databases' => $f->database, 'services' => $f->service] as $kind => $resource) {
        $path = "/api/v1/$kind/{$resource->uuid}/tags";
        $get($path, 200)->assertExactJson([]);
        $resource->tags()->attach($f->tag->id);
        $get($path, 200, 'member')->assertJsonCount(1)
            ->assertJsonPath('0.uuid', $f->tag->uuid)
            ->assertJsonMissingPath('0.team_id');
        $get($path, 403, 'write');
        $get($path, 404, 'foreign');
        $get($path, 401, 'anonymous');
    }
};
