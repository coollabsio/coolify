<?php

use App\Models\User;

return static function (object $f, Closure $get): void {
    $base = '/api/v1/services';
    $path = "$base/{$f->service->uuid}";
    $app = $f->service->applications()->create([
        'image' => 'nginx:alpine', 'name' => 'web', 'status' => 'running:healthy',
        'fqdn' => 'https://web.example.test',
        'domain_port_overrides' => ['https://web.example.test' => 8080],
    ]);
    $database = $f->service->databases()->create([
        'image' => 'postgres:15', 'name' => 'postgres', 'status' => 'running:healthy',
    ]);
    $app->persistentStorages()->create(['name' => 'html', 'mount_path' => '/html']);
    $database->fileStorages()->create([
        'fs_path' => '/data/test.conf', 'mount_path' => '/config/test.conf',
        'is_host_file' => true, 'content' => 'synthetic',
    ]);

    $get($base, 401, 'anonymous');
    $get($base, 403, 'deploy');
    $get($base.'?page=0&per_page=101', 422);
    $get($base.'?name[]=invalid', 422);
    $get($base.'?project_uuid='.$f->other->project->uuid, 200)->assertExactJson([]);
    $get($base.'?environment_uuid='.$f->environment->uuid.'&server_uuid='.$f->server->uuid.'&page=1&per_page=1', 200)
        ->assertJsonPath('0.uuid', $f->service->uuid);
    $get($base.'?status=RUNNING', 200)->assertJsonPath('0.status', 'running:healthy');
    $get($path, 404, 'foreign');
    $get($path, 200)->assertJsonMissingPath('docker_compose_raw');
    $get($path, 200, 'sensitive')->assertJsonPath('docker_compose_raw', $f->service->docker_compose_raw);

    foreach (['applications' => $app, 'databases' => $database] as $kind => $child) {
        $get("$path/$kind", 200)->assertJsonPath('0.uuid', $child->uuid);
        $get("$path/$kind/$child->uuid", 200)->assertJsonMissingPath('id');
        $get("$path/$kind/missing", 404);
        $get("$path/$kind/$child->uuid", 404, 'foreign');
    }
    $get("$path/storages", 404, 'foreign');
    $get("$path/storages", 200)->assertJsonMissingPath('file_storages.0.content');
    $get("$path/storages", 200, 'root')->assertJsonPath('file_storages.0.content', 'synthetic');
    // The parts of a service have no policy for secrets, so a member needs more than a grant for the service.
    $token = fn (User $user, ?array $scopes): string => tap($user->createToken('reader', ['read', 'read:sensitive'], teamId: $f->team->id), fn ($token) => $token->accessToken->update(['scopes' => $scopes]))->plainTextToken;
    $grant = fn (string $scope, string $uuid): array => [['scope' => $scope, 'uuid' => $uuid]];
    $f->member->teams()->updateExistingPivot($f->team->id, ['access' => json_encode([$grant('project', $f->project->uuid)[0] + ['levels' => ['read', 'write', 'read:sensitive']]])]);
    foreach ([null, $grant('project', $f->project->uuid), $grant('resource', $f->service->uuid)] as $scopes) {
        $get("$path/storages", $scopes ? 200 : 403, $token($f->member, $scopes))->assertJsonMissingPath('file_storages.0.content');
        $get("$path/storages", 200, $token($f->user, $scopes))->assertJsonPath('file_storages.0.content', 'synthetic');
    }

    $activity = static fn (string $uuid, string $status) => DB::table('activity_log')->insertGetId([
        'description' => '[]',
        'properties' => json_encode(['team_id' => $f->team->id, 'type_uuid' => $uuid, 'status' => $status, 'operation' => 'database_import', 'exitCode' => 0]),
        'created_at' => '2025-01-02 03:04:05', 'updated_at' => '2025-01-02 03:04:06',
    ]);
    $started = $activity($f->service->uuid, 'in_progress');
    $done = $activity($database->uuid, 'finished');
    $imports = "$path/databases/$database->uuid/imports";
    $get("$path/activities/$started", 200)->assertJsonPath('finished_at', null)->assertJsonPath('output', null);
    $get("$path/activities/$done", 404);
    $get("$path/activities/$started", 404, 'foreign');
    $get("$imports/$done", 200)->assertJsonPath('status', 'finished')->assertJsonPath('output', null);
    $get("$imports/$started", 404);
    $get("$imports/$done", 404, 'foreign');
};
