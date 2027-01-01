<?php

use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\ScheduledDatabaseBackup;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\CloneCases;

$compose = <<<'YAML'
services:
  web:
    image: 'nginx:1.27'
    environment:
      - SERVICE_FQDN_WEB_80
      - 'MODE=${MODE:-production}'
      - PASSWORD=$SERVICE_PASSWORD_WEB
    volumes:
      - 'data:/data'
      - './nginx.conf:/etc/nginx.conf'
      - './empty.conf:/etc/empty.conf'
      - './large.conf:/etc/large.conf'
      - '/srv/outside.conf:/etc/outside.conf'
      - './conf:/conf'
  db:
    image: 'postgres:16'
    volumes:
      - 'db:/var/lib/postgresql/data'
volumes:
  data: null
  db: null
YAML;

return [
    'fixtures' => function (object $f) use ($compose): void {
        $far = CloneCases::servers($f);
        $f->server->forceFill(['private_key_id' => $far->private_key_id])->save();
        $f->server->settings->forceFill(['ssh_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f'])->save();
        $service = $f->service;
        CloneCases::extras($f, $service);
        $service->forceFill(['docker_compose_raw' => $compose, 'compose_parsing_version' => '5', 'config_key' => 'stack', 'config_meta' => json_encode(['a' => 1]), 'description' => "It's a stack"])->save();
        $service->parse();
        $web = ServiceApplication::where(['service_id' => $service->id, 'name' => 'web'])->sole();
        $db = ServiceDatabase::where(['service_id' => $service->id, 'name' => 'db'])->sole();
        $web->forceFill(['uuid' => 'store-web', 'fqdn' => 'https://web.example.com:80', 'status' => 'running:healthy', 'human_name' => 'Front'])->save();
        $db->forceFill(['uuid' => 'store-db', 'status' => 'running:healthy', 'is_log_drain_enabled' => true])->save();
        LocalFileVolume::where('mount_path', '/etc/nginx.conf')->update(['is_directory' => false, 'chown' => '101:101', 'chmod' => '0640']);
        LocalFileVolume::where('mount_path', '/etc/nginx.conf')->sole()->forceFill(['content' => 'worker 1;'])->saveQuietly();
        LocalFileVolume::whereIn('mount_path', ['/etc/empty.conf', '/etc/large.conf', '/etc/outside.conf'])->update(['is_directory' => false, 'content' => null]);
        LocalPersistentVolume::forceCreate(['name' => 'added-later', 'mount_path' => '/later', 'resource_id' => $web->id, 'resource_type' => $web->getMorphClass()]);
        $service->environment_variables()->create(['key' => 'EXTRA', 'value' => 'one', 'comment' => 'note']);
        $service->environment_variables()->create(['key' => 'TEAM', 'value' => '{{ team.SECRET }}']);
        DB::table('environment_variables')->where('key', 'EXTRA')->update(['config_meta' => json_encode(['a' => 1])]);
        $backup = ScheduledDatabaseBackup::create(['uuid' => 'store-backup', 'frequency' => '0 0 * * *', 'enabled' => true, 'save_s3' => true, 'team_id' => $f->team->id, 'database_id' => $db->id, 'database_type' => $db->getMorphClass()]);
        $backup->s3Storages()->attach([CloneCases::s3Storage($f->team->id, 'mine')->id, CloneCases::s3Storage($f->other->team->id, 'theirs')->id]);
        Service::factory()->create($f->location + ['uuid' => 'store-plain', 'name' => 'plain-clone-abcdefgh', 'server_id' => $f->server->id, 'docker_compose_raw' => "services:\n  worker:\n    image: alpine\n", 'compose_parsing_version' => '5'])->parse();
    },
    'run' => function (object $f, Calls $call): void {
        $url = '/api/v1/services/store-service/clone';
        $here = ['destination_uuid' => 'store-destination'];
        CloneCases::refusals($call, 'service');

        $files = [
            ['match' => 'readlink -f', 'stdout' => 'OK'],
            ['match' => 'test -f', 'stdout' => 'OK'],
            ['match' => 'stat -c%s', 'stdout' => '12'],
            ['match' => 'head -c', 'stdout' => 'from server'],
        ];
        $call->outside(ssh: $files);
        // The team variable of the source needs access to the team, and the rows before it stay.
        $call('POST', $url, $here, 422, 'granted');
        $name = $call('POST', $url, $here, 201, 'write')['uuid'];
        $call('POST', "/api/v1/services/$name/clone", $here + ['clone_volumes' => true], 201);
        DB::table('local_file_volumes')->whereIn('mount_path', ['/etc/empty.conf', '/etc/large.conf'])->update(['content' => null, 'is_directory' => false]);
        $call->outside(ssh: [['match' => 'stat -c%s', 'stdout' => '99999999']] + $files);
        $call('POST', $url, $here + ['name' => 'My clone', 'clone_volumes' => true], 201);
        DB::table('local_file_volumes')->whereIn('mount_path', ['/etc/empty.conf', '/etc/large.conf'])->update(['content' => null, 'is_directory' => false]);
        $call->outside(ssh: [['match' => 'readlink -f', 'stdout' => 'OK'], ['match' => 'test -f', 'stdout' => 'NOK']]);
        $call('POST', $url, ['destination_uuid' => 'far-destination', 'clone_volumes' => true], 201);
        $call->outside(ssh: [['match' => '', 'exit_code' => 255, 'stderr' => 'no route to the server']]);
        $call('POST', $url, ['destination_uuid' => 'far-swarm', 'name' => null], 201);
        $call('POST', '/api/v1/services/store-plain/clone', $here, 201);
    },
];
