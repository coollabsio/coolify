<?php

use App\Models\Server;
use App\Models\SwarmDocker;
use Illuminate\Support\Facades\DB;

return static function (object $f, Closure $get): void {
    $swarm = SwarmDocker::create(['server_id' => $f->server->id, 'name' => 'Swarm', 'network' => 'swarm-net']);
    $destinations = '/api/v1/destinations';
    $server = '/api/v1/servers/'.$f->server->uuid;
    $get($destinations, 401, 'anonymous');
    $get($destinations, 403, 'deploy');
    $get($destinations, 403, 'server');
    $get($server.'/destinations', 403, 'project');
    $get($server.'/destinations', 200, 'server')->assertJsonCount(2);
    foreach ([$destinations, $server.'/destinations'] as $path) {
        $get($path, 200)->assertJsonCount(2)
            ->assertJsonPath('0.type', 'standalone')
            ->assertJsonPath('0.uuid', $f->destination->uuid)
            ->assertJsonPath('1.type', 'swarm')
            ->assertJsonPath('1.uuid', $swarm->uuid)
            ->assertJsonMissingPath('0.id');
    }
    foreach ([$f->destination, $swarm] as $docker) {
        $get($destinations.'/'.$docker->uuid, 200)
            ->assertJsonPath('network', $docker->network)
            ->assertJsonPath('server_uuid', $f->server->uuid);
        $get($destinations.'/'.$docker->uuid, 404, 'foreign');
    }
    $get($server.'/destinations', 404, 'foreign');
    $get($destinations.'/missing', 404);

    $proxy = $server.'/proxy';
    $get($proxy, 404, 'foreign');
    $get($proxy, 403, 'deploy');
    $get($proxy, 401, 'anonymous');
    $get($proxy, 200, 'sensitive')->assertJsonPath('configuration', null)
        ->assertJsonPath('unknown_host_status', 404);
    $configuration = "services:\n  proxy:\n    image: test\n";
    $f->server->forceFill([
        'proxy' => ['type' => 'TRAEFIK', 'status' => 'running', 'redirect_enabled' => false, 'last_saved_proxy_configuration' => $configuration],
        'proxy_error_page' => '<p>Unavailable</p>',
    ])->saveQuietly();
    $f->server->settings->forceFill(['generate_exact_labels' => true, 'traefik_certificate_resolver' => 'none'])->saveQuietly();
    $get($proxy, 200)->assertJsonMissingPath('configuration')
        ->assertJsonPath('unknown_host_status', 503)
        ->assertJsonPath('redirect_enabled', false)
        ->assertJsonPath('generate_exact_labels', true)
        ->assertJsonPath('traefik_certificate_resolver', null);
    $get($proxy, 200, 'server')->assertJsonMissingPath('configuration');
    $get($proxy, 200, 'member')->assertJsonMissingPath('configuration');
    $get($proxy, 403, 'project');
    $get($proxy, 200, 'sensitive')->assertJsonPath('configuration', $configuration);
    $get($proxy, 200, 'root')->assertJsonPath('configuration', $configuration);

    $f->server->forceFill([
        'proxy' => ['redirect_url' => 'https://proxy.example.test', 'last_saved_proxy_configuration' => " \n "],
    ])->saveQuietly();
    $get($proxy, 200, 'sensitive')->assertJsonPath('configuration', null)
        ->assertJsonPath('redirect_enabled', true)
        ->assertJsonPath('redirect_url', 'https://proxy.example.test');

    // Distinguish an empty server from a deleted server without firing remote operations.
    $empty = Server::factory()->create(['team_id' => $f->team->id]);
    DB::table('standalone_dockers')->where('server_id', $empty->id)->delete();
    $get('/api/v1/servers/'.$empty->uuid.'/destinations', 200)->assertExactJson([]);
    $get('/api/v1/servers/'.$empty->uuid.'/proxy', 403, 'server');
    DB::table('servers')->where('id', $f->server->id)->update(['deleted_at' => now()]);
    $get($server.'/destinations', 404);
    $get($destinations, 200)->assertExactJson([]);
    $get($proxy, 404, 'root');
};
