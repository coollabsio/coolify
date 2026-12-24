<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\CloudProviderToken;
use App\Models\DnsProviderZone;
use App\Models\IntegrationToken;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\ManagedDnsRecord;
use App\Models\PrivateKey;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledTask;
use App\Models\ScheduledVolumeBackup;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\Tag;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\DB;
use phpseclib3\Crypt\EC;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

/** Delete servers, their SSH key, and the archives of transferred servers. */
$hostKey = fn (string $letter): string => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI'.str_repeat($letter, 43);

return [
    'fixtures' => function (object $f) use ($hostKey): void {
        $key = PrivateKey::factory()->create(['team_id' => $f->team->id, 'uuid' => 'store-key', 'name' => 'Key']);
        // The same key material in another team, saved before fingerprints existed.
        $twin = PrivateKey::withoutEvents(fn () => PrivateKey::forceCreate(['team_id' => $f->other->team->id, 'uuid' => 'other-key', 'name' => 'Twin', 'private_key' => $key->private_key]));
        $foreign = PrivateKey::forceCreate(['team_id' => $f->other->team->id, 'uuid' => 'other-key-2', 'name' => 'Different', 'private_key' => EC::createKey('Ed25519')->toString('OpenSSH')]);
        $number = 10;
        $server = function (string $name, array $attributes = [], array $settings = [], ?object $owner = null) use ($f, $key, &$number): Server {
            $server = Server::factory()->create($attributes + ['uuid' => "store-$name", 'team_id' => ($owner ?? $f)->team->id, 'name' => $name, 'ip' => '10.0.1.'.$number++, 'private_key_id' => $key->id]);
            $server->settings->update($settings + ['is_reachable' => true, 'is_usable' => true]);

            return $f->servers[$name] = $server;
        };
        foreach (['plain', 'second', 'busy', 'forced', 'kept', 'body'] as $name) {
            $server($name);
        }
        $server('extra', ['user' => 'deployer']);
        $server('idle', [], ['is_usable' => false]);
        $server('cloud', ['hetzner_server_id' => 42, 'vultr_instance_id' => 'v-1']);
        $server('droplet', ['digitalocean_droplet_id' => 7]);
        foreach (['away', 'tunnel'] as $name) {
            $server($name)->forceFill(['server_metadata' => ['transfer' => ['status' => 'transferred']]])->save();
        }
        // The user of each server decides which other records count as the same host.
        $server('key', ['user' => 'solo']);
        $server('shared', ['user' => 'pair']);
        $server('alias', ['user' => 'pair', 'ip' => 'ALIAS.example.com.'], [], $f->other)->forceFill(['private_key_id' => $twin->id])->save();
        $server('pinned', ['user' => 'trio'], ['ssh_host_key' => $hostKey('A')." comment\n".$hostKey('B')]);
        $server('machine', ['user' => 'trio'], ['ssh_host_key' => $hostKey('C')], $f->other)->forceFill(['private_key_id' => $twin->id])->save();
        $server('stranger', ['user' => 'trio'], [], $f->other)->forceFill(['private_key_id' => $foreign->id])->save();
        $server('match', ['user' => 'quad'], ['ssh_host_key' => $hostKey('D')]);
        $server('matched', ['user' => 'quad'], ['ssh_host_key' => $hostKey('E')."\r\n".$hostKey('D')], $f->other)->forceFill(['private_key_id' => $twin->id])->save();
        $server('named', ['user' => 'five', 'ip' => 'named.example.com'], ['ssh_host_key' => $hostKey('F')]);
        $server('other-name', ['user' => 'five'], ['ssh_host_key' => $hostKey('G')]);
        $server('broken', ['user' => 'six']);
        $server('off', ['user' => 'seven'], ['is_reachable' => false]);
        $server('disabled', ['user' => 'eight'], ['force_disabled' => true]);

        $place = fn (Server $server): array => ['environment_id' => $f->environment->id, 'destination_id' => $server->standaloneDockers()->firstOrFail()->id, 'destination_type' => StandaloneDocker::class];
        foreach (['busy', 'forced'] as $name) {
            Application::factory()->create($place($f->servers[$name]) + ['uuid' => "store-app-$name", 'name' => $name]);
        }
        $f->application->settings->update(['stop_grace_period' => 12]);
        foreach (['extra', 'idle', 'kept', 'busy', 'away'] as $name) {
            DB::table('additional_destinations')->insert(['application_id' => $f->application->id, 'server_id' => $f->servers[$name]->id, 'standalone_docker_id' => $f->servers[$name]->standaloneDockers()->firstOrFail()->id, 'status' => 'running:healthy']);
        }
        $token = $f->user->createToken('server', ['read', 'delete'], teamId: $f->team->id);
        $token->accessToken->update(['scopes' => [['scope' => 'server', 'uuid' => $f->servers['second']->uuid]]]);
        $f->tokens['server'] = $token->plainTextToken;

        $f->tokens['remover'] = $f->user->createToken('remover', ['delete'], teamId: $f->team->id)->plainTextToken;

        // The archive has one resource of each kind with everything that a resource can have.
        $away = $place($f->servers['away']);
        $tag = Tag::create(['name' => 'archive', 'team_id' => $f->team->id]);
        $integration = IntegrationToken::forceCreate(['uuid' => 'store-cloudflare', 'team_id' => $f->team->id, 'provider' => 'cloudflare', 'name' => 'Cloudflare', 'token' => 'store-secret', 'capabilities' => ['dns']]);
        $zone = DnsProviderZone::forceCreate(['uuid' => 'store-zone', 'integration_token_id' => $integration->id, 'provider_zone_id' => 'cf-zone', 'name' => 'example.com']);
        $dns = function (string $name, Model ...$owners) use ($f, $zone, $integration): void {
            $record = ManagedDnsRecord::forceCreate(['uuid' => "record-$name", 'team_id' => $f->team->id, 'integration_token_id' => $integration->id, 'dns_provider_zone_id' => $zone->id, 'provider_record_id' => $name, 'type' => 'A', 'name' => "$name.example.com", 'content' => '192.0.2.1', 'owned' => true]);
            foreach ($owners as $owner) {
                $record->addReference($owner);
            }
        };
        $storage = function (Model $owner) use ($f): void {
            $volume = LocalPersistentVolume::create(['name' => "$owner->uuid-data", 'mount_path' => '/extra', 'resource_id' => $owner->id, 'resource_type' => $owner::class]);
            $file = LocalFileVolume::withoutEvents(fn () => LocalFileVolume::forceCreate(['uuid' => "file-$owner->uuid", 'fs_path' => '/data/x', 'mount_path' => '/x', 'content' => 'x', 'resource_id' => $owner->id, 'resource_type' => $owner::class]));
            foreach ([$volume, $file] as $backupable) {
                ScheduledVolumeBackup::forceCreate(['uuid' => 'backup-'.class_basename($backupable)."-$owner->uuid", 'team_id' => $f->team->id, 'frequency' => 'daily', 'backupable_type' => $backupable::class, 'backupable_id' => $backupable->id]);
            }
        };
        $schedule = fn (Model $owner) => ScheduledDatabaseBackup::forceCreate(['uuid' => "backup-$owner->uuid", 'team_id' => $f->team->id, 'frequency' => 'daily', 'database_type' => $owner::class, 'database_id' => $owner->id]);
        $common = function (Model $owner) use ($f, $tag): void {
            $owner->environment_variables()->create(['key' => 'A', 'value' => 'b']);
            DB::table('taggables')->insert(['tag_id' => $tag->id, 'taggable_id' => $owner->id, 'taggable_type' => $owner::class]);
            DB::table('stars')->insert(['user_id' => $f->user->id, 'starrable_type' => $owner::class, 'starrable_id' => $owner->id, 'created_at' => now(), 'updated_at' => now()]);
        };
        $app = Application::factory()->create($away + ['uuid' => 'away-app', 'name' => 'away app', 'fqdn' => 'https://app.example.com:3000', 'noindex_domains' => ['https://app.example.com']]);
        $compose = Application::withoutEvents(fn () => Application::factory()->create($away + ['uuid' => 'away-compose', 'name' => 'away compose', 'build_pack' => 'dockercompose', 'fqdn' => null, 'docker_compose_raw' => "services:\n  db:\n    image: postgres:16\n"]));
        $service = Service::factory()->create($away + ['uuid' => 'away-service', 'name' => 'away service', 'server_id' => $f->servers['away']->id]);
        $web = ServiceApplication::forceCreate(['service_id' => $service->id, 'uuid' => 'away-web', 'name' => 'web', 'image' => 'nginx', 'fqdn' => 'https://web.example.com', 'status' => 'running']);
        $data = ServiceDatabase::forceCreate(['service_id' => $service->id, 'uuid' => 'away-data', 'name' => 'data', 'status' => 'running']);
        $part = ServiceDatabase::forceCreate(['application_id' => $compose->id, 'uuid' => 'away-part', 'name' => 'db', 'status' => 'running']);
        array_map($common, [$app, $service]);
        array_map($storage, [$app, $web, $data, $part]);
        array_map($schedule, [$data, $part]);
        ScheduledTask::forceCreate(['uuid' => 'task-app', 'name' => 'task', 'command' => 'true', 'frequency' => 'daily', 'application_id' => $app->id, 'team_id' => $f->team->id]);
        ScheduledTask::forceCreate(['uuid' => 'task-service', 'name' => 'task', 'command' => 'true', 'frequency' => 'daily', 'service_id' => $service->id, 'team_id' => $f->team->id]);
        $preview = ApplicationPreview::forceCreate(['uuid' => 'away-preview', 'application_id' => $app->id, 'pull_request_id' => 7, 'pull_request_html_url' => '', 'fqdn' => 'https://7.example.com']);
        foreach ([[$app, 'finished'], [$f->application, 'queued']] as [$owner, $status]) {
            ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::forceCreate(['application_id' => (string) $owner->id, 'deployment_uuid' => "deployment-$owner->uuid", 'pull_request_id' => 0, 'status' => $status,
                'server_id' => $f->servers['away']->id, 'server_name' => 'away', 'application_name' => $owner->name, 'destination_id' => '1', 'commit' => 'HEAD', 'logs' => '[]']));
        }
        foreach (Fixtures::databaseKinds() as $kind) {
            $database = Fixtures::database($f, $kind, $away + ['uuid' => "away-$kind", 'name' => "away $kind"]);
            $common($database);
            $schedule($database);
        }
        $storage($database);
        $dns('app', $app, $preview);
        $dns('web', $web);
        $dns('both', $app, $f->application);
        $dns('tunnel', $f->servers['tunnel']);
        $dns('stays', $f->application);
    },
    'run' => function (object $f, Calls $call): void {
        $path = fn (string $name, string $query = ''): string => "/api/v1/servers/store-$name$query";
        $plain = $path('plain');

        // Access
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'write' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'scopedElsewhere' => 403, 'foreign' => 404] as $role => $status) {
            $call('DELETE', $plain, null, $status, $role);
        }
        $call('DELETE', $plain, null, 403, 'server');
        $call('DELETE', $path('missing'), null, 404);
        $call('DELETE', "/api/v1/servers/{$f->other->server->uuid}", null, 404);
        $call->withOtherUuid('DELETE', $plain, 'store-off', [], 403, 'server');
        $call->withOtherUuid('DELETE', $plain, 'store-off', null, 403, 'server');
        $call->withOtherUuid('DELETE', $path('missing'), 'store-plain', null, 404);

        // Options
        foreach (['delete_from_provider', 'remove_ssh_key', 'remove_resources_from_server'] as $option) {
            foreach (['maybe', '2'] as $value) {
                $call('DELETE', "$plain?$option=$value", null, 422);
            }
        }
        foreach (['delete_from_provider=1', 'remove_ssh_key=yes'] as $query) {
            $call('DELETE', $path('away', "?$query"), null, 422);
        }
        $call('DELETE', $path('busy'), null, 400);
        $call('DELETE', $path('busy', '?force=maybe'), null, 400);
        $call('DELETE', $path('busy', '?force=1'), null, 403, 'remover');
        $call('DELETE', "$plain?delete_from_provider=on", null, 422);
        $call('DELETE', $path('cloud', '?delete_from_provider=1'), null, 422);
        $token = fn (string $provider) => CloudProviderToken::factory()->create(['uuid' => "store-$provider", 'team_id' => $f->team->id, 'provider' => $provider, 'name' => $provider]);
        $token('hetzner');
        $call('DELETE', $path('cloud', '?delete_from_provider=1'), null, 422);
        $token('vultr');
        $call('DELETE', $path('cloud', '?delete_from_provider=1'), null, 403, 'remover');

        // The key of the SSH user
        $call('DELETE', $path('busy', '?remove_ssh_key=1&force=1'), null, 422);
        $call('DELETE', $path('kept', '?remove_ssh_key=1'), null, 422);
        $call('DELETE', $path('off', '?remove_ssh_key=1'), null, 422);
        $call('DELETE', $path('disabled', '?remove_ssh_key=1'), null, 422);
        $call->outside(ssh: [['match' => 'authorized_keys', 'exit_code' => 1, 'stderr' => "Cannot create the lock file in ~/.ssh of the SSH user: postgres://u:secret@db\n"]]);
        $call('DELETE', $path('broken', '?remove_ssh_key=1'), null, 422);
        $call->outside();
        foreach (['broken', 'key', 'shared', 'pinned', 'match', 'named'] as $name) {
            $call('DELETE', $path($name, '?remove_ssh_key=true'), null, 200, 'remover');
        }

        // Deletion
        $call('DELETE', $plain, null, 200, 'remover');
        $call('DELETE', $plain, null, 404, 'remover');
        $call('DELETE', $path('second'), null, 403, 'server');
        $call->withOtherUuid('DELETE', $path('off'), 'store-body', null);
        $call('DELETE', $path('cloud', '?delete_from_provider=1&remove_ssh_key=1'), null, 200);
        $call('DELETE', $path('droplet', '?force=TRUE'), null, 200, 'root');
        $call('DELETE', $path('kept', '?remove_resources_from_server=0'), null, 200, 'remover');
        $call->outside(ssh: [['match' => 'docker ps', 'stdout' => json_encode(['ID' => 'a', 'Names' => "it's-1", 'Labels' => ''])."\n".json_encode(['ID' => 'b', 'Names' => 'pr', 'Labels' => 'coolify.pullRequestId=3'])."\n".json_encode(['ID' => 'c', 'Names' => 'two', 'Labels' => 'coolify.pullRequestId=0'])."\n"]]);
        $call('DELETE', $path('extra'), null, 200, 'remover');
        $call->mayLog('Could not stop the containers of an application on a deleted server.', 'could not stop the containers of application');
        $call('DELETE', $path('idle'), null, 200, 'remover');
        $call->outside();
        $call('DELETE', $path('forced', '?force=1&remove_resources_from_server=false'), null, 200);
        $call('DELETE', $path('away'), null, 200, 'remover');
        $call('DELETE', $path('tunnel', '?force=1&remove_resources_from_server=1'), null, 200, 'remover');

        // The server of Coolify itself
        $f->instanceServer = Server::factory()->create(['id' => 0, 'uuid' => 'root-server', 'team_id' => 0, 'name' => 'localhost', 'ip' => 'host.docker.internal']);
        foreach (['', '?force=1', '?delete_from_provider=1', '?remove_ssh_key=1'] as $query) {
            $call('DELETE', "/api/v1/servers/root-server$query", null, 400, 'instance');
        }
    },
];
