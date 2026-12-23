<?php

use App\Models\DockerCleanupExecution;

return static function (object $f, Closure $get): void {
    $base = '/api/v1/servers';
    $path = "$base/{$f->server->uuid}";
    $get($base, 401, 'anonymous');
    $get($base, 403, 'write');
    $get($base, 200)->assertJsonCount(1)->assertJsonPath('0.uuid', $f->server->uuid)
        ->assertJsonMissingPath('0.settings.sentinel_token');
    $get($base, 200, 'server')->assertJsonCount(1);
    $get($base, 200, 'sensitive')->assertJsonStructure([['settings' => ['sentinel_token']]]);
    $f->server->proxy->set('last_saved_proxy_configuration', 'sample');
    $f->server->forceFill(['server_metadata' => [
        'migration' => ['log' => 'sample', 'error' => 'sample', 'state' => 'done'],
    ]])->saveQuietly();
    $get($path, 200, 'member')->assertJsonMissingPath('validation_logs')
        ->assertJsonMissingPath('proxy.last_saved_proxy_configuration')
        ->assertJsonMissingPath('server_metadata.migration.log')
        ->assertJsonMissingPath('server_metadata.migration.error')
        ->assertJsonPath('server_metadata.migration.state', 'done');
    $get("$path?resources=true", 200)->assertJsonCount(3, 'resources');
    $get($path, 200, 'root')->assertJsonPath('proxy.last_saved_proxy_configuration', 'sample');
    $get($path, 404, 'foreign');
    $get("$base/missing", 404);

    $f->application->forceFill(['fqdn' => 'https://store.example.test:8080/path,http://[2001:db8::1]:8080'])->saveQuietly();
    $get("$path/domains", 200)->assertJsonPath('0.domains', ['store.example.test', '[2001:db8::1]']);
    $get("$path/domains?uuid={$f->application->uuid}", 200);
    $get("$path/domains?uuid={$f->other->application->uuid}", 404);

    $f->server->settings->forceFill([
        'logdrain_type' => 'axiom',
        'logdrain_config' => ['axiom' => ['dataset_name' => 'sample', 'api_key' => 'sample']],
        'is_swarm_worker' => true,
    ])->saveQuietly();
    $get("$path/sentinel", 200)->assertJsonPath('is_sentinel_enabled', false)
        ->assertJsonMissingPath('sentinel_token');
    $get("$path/sentinel", 200, 'sensitive')->assertJsonStructure(['sentinel_token']);
    $get("$path/log-drains", 200)->assertJsonPath('logdrain_axiom_dataset_name', 'sample')
        ->assertJsonMissingPath('logdrain_axiom_api_key');
    $get("$path/log-drains", 200, 'sensitive')->assertJsonPath('logdrain_axiom_api_key', 'sample');
    $get("$path/cloudflare-tunnel", 200);
    $get("$path/image-scanning", 200);
    $get("$path/image-scanning", 403, 'member');
    $get("$path/docker-cleanup", 200);
    DockerCleanupExecution::create(['server_id' => $f->server->id, 'status' => 'success', 'message' => 'Done', 'finished_at' => now()]);
    $get("$path/docker-cleanup/executions", 200)->assertJsonCount(1);
    $get("$path/docker-cleanup/executions?page=2&per_page=1", 200)->assertJsonCount(0);
    $get("$path/docker-cleanup/executions?per_page=101", 422);
    foreach (['docker-cleanup', 'docker-cleanup/executions', 'image-scanning', 'domains', 'cloudflare-tunnel', 'log-drains', 'sentinel'] as $endpoint) {
        $get("$path/$endpoint", 404, 'foreign');
    }
};
