<?php

use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentConfigRevision;

return static function (object $f, Closure $get): void {
    $link = EnvironmentConfigLink::create([
        'environment_id' => $f->environment->id,
        'mode' => 'git',
        'branch' => 'main',
        'repository' => 'https://example.test/team/app',
        'auto_apply' => false,
        'read_server_id' => $f->server->id,
        'destination_type' => $f->destination->getMorphClass(),
        'destination_id' => $f->destination->id,
        'suspended_at' => '2025-01-02 03:04:05',
        'webhook_secret' => 'fixture-only',
    ]);
    $path = '/api/v1/config/links/'.$link->uuid;
    $history = $path.'/revisions';
    $get($history, 200)->assertExactJson([]);
    foreach ([$path, $history] as $url) {
        $get($url, 401, 'anonymous');
        $get($url, 403, 'write');
        $get($url, 404, 'foreign')->assertJsonPath('message', 'Link not found.');
        $get($url, 403, 'server');
        $get($url, 403, 'project');
        $get($url, 403, 'application');
    }
    $get('/api/v1/config/links/missing', 404);
    $get($path, 200, 'root')->assertJsonMissingPath('webhook_secret')
        ->assertJsonPath('destination_uuid', $f->destination->uuid)
        ->assertJsonPath('last_applied_revision_uuid', null);
    $revision = EnvironmentConfigRevision::create([
        'link_id' => $link->id,
        'trigger' => 'push',
        'status' => 'applied',
        'commit_sha' => 'abc123',
        'file_hash' => str_repeat('a', 64),
        'file_contents' => 'fixture contents',
        'approved_at' => '2025-01-02 05:00:00',
        'applied_at' => '2025-01-02 05:02:00',
        'plan' => [
            'changes' => [
                ['key' => 'web', 'path' => 'command', 'secret' => false, 'from' => 'abc', 'to' => 'def'],
                ['key' => 'db', 'path' => 'files', 'from' => null, 'to' => ['a', 'b']],
            ],
            'destructive' => true,
        ],
    ]);
    $link->update(['last_applied_revision_id' => $revision->id]);
    $get($path, 200)->assertJsonPath('last_applied_revision_uuid', $revision->uuid);
    foreach (['member', 'read'] as $role) {
        $get($history, 200, $role)->assertJsonMissingPath('0.file_contents')
            ->assertJsonPath('0.plan.changes.0.from', null)
            ->assertJsonPath('0.plan.changes.0.secret', true)
            ->assertJsonPath('0.plan.changes.1.to', null);
    }
    foreach (['sensitive', 'root'] as $role) {
        $get($history, 200, $role)->assertJsonPath('0.plan.changes.0.from', 'abc')
            ->assertJsonPath('0.plan.changes.1.to', ['a', 'b']);
    }
    foreach (range(1, 51) as $index) {
        $link->revisions()->create(['trigger' => 'push', 'status' => 'failed', 'error' => "Failure $index"]);
    }
    $get($history.'?take=1', 200)->assertJsonCount(50)
        ->assertJsonPath('0.error', 'Failure 51')->assertJsonPath('49.error', 'Failure 2');

    $link->update(['mode' => 'api', 'read_server_id' => null, 'destination_type' => null, 'destination_id' => null]);
    $get($path, 200)->assertJsonPath('server_uuid', null)->assertJsonPath('destination_uuid', null);
};
