<?php

return static function (object $f, Closure $get): void {
    $path = "/api/v1/servers/{$f->server->uuid}/transfer";
    $get($path, 401, 'anonymous');
    $get($path, 403, 'deploy');
    $get($path, 403, 'project');
    $get($path, 403, 'server');
    $get($path, 404, 'foreign');
    $get('/api/v1/servers/missing/transfer', 404);
    $get($path, 200)->assertJsonPath('transfer', [])->assertJsonPath('migration', null);

    $save = static fn (?array $metadata) => $f->server->forceFill(['server_metadata' => $metadata])->saveQuietly();
    $save(['transfer' => null, 'migration' => 'text']);
    $get($path, 200);
    $save(['migration' => ['log' => ['sample'], 'error' => 'sample']]);
    $get($path, 200, 'member')->assertJsonPath('migration', []);
    $save([
        'os' => 'debian',
        'transfer' => ['status' => 'transferred', 'export_id' => 'one', 'claimed_at' => null, 'claim_token' => 'private', 'target_instance_url' => 'https://target.example.test'],
        'migration' => ['status' => 'failed', 'progress' => 1.0, 'steps' => new stdClass, 'log' => [['line' => 'sample']], 'error' => 'sample'],
    ]);
    foreach (['read', 'write', 'root', 'sensitive'] as $role) {
        $get($path, 200, $role)->assertJsonPath('migration.error', 'sample')
            ->assertJsonMissingPath('transfer.claim_token')->assertJsonMissingPath('os');
    }
    $get($path, 200, 'member')->assertJsonMissingPath('migration.error')->assertJsonMissingPath('migration.log')
        ->assertJsonPath('migration.status', 'failed');
};
