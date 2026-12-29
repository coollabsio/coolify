<?php

use App\Models\IntegrationToken;
use App\Models\S3Storage;
use Illuminate\Support\Str;

return static function (object $f, Closure $get): void {
    $dns = IntegrationToken::create([
        'team_id' => $f->team->id,
        'name' => 'Zone manager',
        'provider' => 'cloudflare',
        'capabilities' => ['dns'],
        'metadata' => ['automatic_dns' => false, 'proxied_dns' => true, 'zones_synced_at' => '2026-03-16T05:30:00Z'],
        'token' => Str::random(),
    ]);
    $dns->dnsZones()->create(['provider_zone_id' => 'zone-1', 'name' => 'example.test']);
    $tokens = '/api/v1/security/integration-tokens';
    $get($tokens, 401, 'anonymous');
    $get($tokens, 403, 'project');
    $get($tokens, 403, 'member');
    $get($tokens, 403, 'deploy');
    $get($tokens, 200, 'foreign')->assertJsonCount(0);
    $get($tokens, 200, 'root')->assertJsonCount(1)->assertJsonMissingPath('0.token');
    $detail = $tokens.'/'.$dns->uuid;
    $get($detail, 404, 'foreign');
    $get($detail, 403, 'member');
    $get($detail, 200, 'sensitive')
        ->assertJsonPath('dns_zones_count', 1)
        ->assertJsonPath('automatic_dns', false)
        ->assertJsonPath('proxied_dns', true)
        ->assertJsonMissingPath('metadata')
        ->assertJsonMissingPath('token');

    $storage = S3Storage::create([
        'team_id' => $f->team->id, 'name' => 'Backup', 'bucket' => 'backups',
        'key' => Str::random(), 'secret' => Str::random(), 'endpoint' => 'https://storage.example.test',
    ]);
    $storages = '/api/v1/s3-storages';
    $get($storages, 401, 'anonymous');
    $get($storages, 403, 'deploy');
    $get($storages, 403, 'project');
    $get($storages, 200, 'foreign')->assertJsonCount(0);
    $get($storages, 200)->assertJsonMissingPath('0.key')->assertJsonMissingPath('0.secret');
    $one = $storages.'/'.$storage->uuid;
    $get($one, 404, 'foreign');
    $get($one, 200, 'member')->assertJsonMissingPath('key')->assertJsonMissingPath('secret');
    $get($one, 200)->assertJsonMissingPath('id')->assertJsonMissingPath('private_key_id');
    $sensitive = $get($one, 200, 'sensitive');
    expect($sensitive->json('key') === $storage->key && $sensitive->json('secret') === $storage->secret)->toBeTrue();
    S3Storage::create([
        'team_id' => $f->team->id, 'name' => 'Remote', 'type' => 'sftp', 'endpoint' => 'sftp://storage.example.test',
        'key' => Str::random(), 'secret' => Str::random(),
    ]);
    $get($storages, 200, 'root')->assertJsonCount(2)->assertJsonPath('1.private_key_uuid', null);

    $source = IntegrationToken::create([
        'team_id' => $f->team->id, 'provider' => 'vault', 'name' => 'Source',
        'capabilities' => ['secrets'], 'token' => Str::random(),
    ]);
    $get($tokens.'/'.$source->uuid, 200)->assertJsonMissingPath('dns_zones_count');
    foreach (['applications' => $f->application, 'services' => $f->service, 'databases' => $f->database] as $family => $resource) {
        $path = '/api/v1/'.$family.'/'.$resource->uuid.'/secret-manager';
        $get($path, 401, 'anonymous');
        $get($path, 403, 'deploy');
        $get($path, 404, 'foreign');
        $get($path.'?name=Bad', 422)->assertJsonValidationErrors('name');
        $get($path, 200)->assertJsonPath('linked', false)->assertJsonPath('available_tokens.0.uuid', $source->uuid);
        $get($path, 200, 'project')->assertJsonCount(0, 'available_tokens');
        $resource->secretManagerLinks()->create([
            'name' => 'shared', 'integration_token_id' => $source->id, 'settings' => ['mount' => 'team', 'path' => 'config'],
        ]);
        $get($path.'?name=shared', 200, 'project')
            ->assertJsonPath('linked', true)
            ->assertJsonPath('settings.path', 'config')
            ->assertJsonPath('available_tokens.0.uuid', $source->uuid)
            ->assertJsonMissingPath('sources.0.token');
    }
};
