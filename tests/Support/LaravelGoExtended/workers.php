<?php

use App\Models\User;
use Illuminate\Testing\TestResponse;
use Tests\Support\LaravelGoWorkers;

return static function (object $f, Closure $get): void {
    $path = '/api/v1/workers';
    $go = ['COOLIFY_API_EFFECTS' => 'true', 'COOLIFY_CACHE_URL' => getenv('LARAVEL_GO_CACHE_URL'), 'REDIS_PREFIX' => getenv('REDIS_PREFIX'), 'CACHE_PREFIX' => 'cache_', 'HORIZON_PREFIX' => 'horizon:'];
    $member = User::factory()->create();
    $member->teams()->attach(0, ['role' => 'member']);
    $rootMember = $member->createToken('root member', ['read'], teamId: 0)->plainTextToken;
    $get = fn (string $path, int $status, string $role, array $env): TestResponse => $get($path, $status, $role, $env, php: false);
    try {
        LaravelGoWorkers::clear();
        $get($path, 200, 'instance', $go)->assertExactJson(LaravelGoWorkers::nothing());

        LaravelGoWorkers::fill();
        $get($path, 200, 'instance', $go)->assertExactJson(LaravelGoWorkers::expected());

        $get("$path/failed-jobs", 200, 'instance', $go)->assertExactJson(['failed_jobs' => []]);
        LaravelGoWorkers::fail();
        $get("$path/failed-jobs", 200, 'instance', $go)->assertExactJson(['failed_jobs' => LaravelGoWorkers::failed()]);
        foreach (LaravelGoWorkers::details() as $uuid => $details) {
            $get("$path/failed-jobs/$uuid", 200, 'instanceSensitive', $go)->assertExactJson($details);
            $get("$path/failed-jobs/$uuid", 200, 'instance', $go)->assertExactJson(array_diff_key($details, ['exception' => null]));
            $get("$path/failed-jobs/$uuid", 403, $rootMember, $go)->assertJsonMissingPath('uuid');
        }
        $get("$path/failed-jobs/missing", 404, 'instance', $go)->assertExactJson(['message' => 'Failed job not found.']);
        foreach (['anonymous' => 401, 'read' => 403, 'root' => 403, $rootMember => 403] as $role => $status) {
            $get("$path/failed-jobs", $status, $role, $go)->assertJsonMissingPath('failed_jobs');
        }

        $get($path, 401, 'anonymous', $go);
        foreach (['read', 'root', 'member', 'foreign'] as $role) {
            $get($path, 403, $role, $go)->assertExactJson(['message' => 'Workers require a root-team API token.']);
        }
        foreach (['write', 'deploy', 'project', 'server', $rootMember] as $role) {
            $get($path, 403, $role, $go)->assertJsonMissingPath('nodes');
        }

        LaravelGoWorkers::breakQueues();
        $get($path, 500, 'instance', $go)->assertExactJson(['message' => 'Server Error']);
    } finally {
        LaravelGoWorkers::clear();
    }
};
