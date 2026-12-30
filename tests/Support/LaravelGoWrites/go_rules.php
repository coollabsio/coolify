<?php

use App\Models\ApplicationDeploymentQueue;
use App\Models\EnvironmentConfigLink;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\Server;
use App\Models\StandaloneDocker;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;
use phpseclib3\Crypt\EC;
use Tests\Support\LaravelGoWrites\Support\Calls;

/** The rules that the API has only in Go. backend/README.md lists them as intended differences. */
return [
    'runtimes' => ['go'],
    'fixtures' => function (object $f): void {
        $key = PrivateKey::factory()->create(['uuid' => 'store-key', 'team_id' => $f->team->id]);
        PrivateKey::factory()->create(['uuid' => 'store-second-key', 'team_id' => $f->team->id, 'private_key' => EC::createKey('Ed25519')->toString('OpenSSH')]);
        $f->server->update(['private_key_id' => $key->id]);
        $f->second = Server::factory()->create(['uuid' => 'server-second', 'team_id' => $f->team->id, 'name' => 'second', 'ip' => '10.0.0.3', 'private_key_id' => $key->id]);
        $f->second->settings->update(['is_reachable' => true, 'is_usable' => true]);
        $f->attached = StandaloneDocker::query()->where('server_id', $f->second->id)->sole();
        $f->attached->forceFill(['uuid' => 'destination-second'])->save();
        foreach (['usable' => true, 'broken' => false] as $name => $usable) {
            S3Storage::forceCreate(['uuid' => "store-$name", 'name' => $name, 'type' => 's3', 'region' => 'eu', 'key' => 'login', 'secret' => 'store-secret', 'bucket' => 'bucket', 'endpoint' => 'http://s3.example.com', 'team_id' => $f->team->id, 'is_usable' => $usable]);
        }
        ScheduledDatabaseBackup::forceCreate(['uuid' => 'store-schedule', 'team_id' => $f->team->id, 'frequency' => 'daily', 'database_id' => $f->database->id, 'database_type' => $f->database->getMorphClass()]);
        EnvironmentConfigLink::forceCreate(['uuid' => 'store-link', 'environment_id' => $f->environment->id, 'mode' => 'api', 'auto_apply' => false, 'read_server_id' => $f->server->id]);
    },
    'run' => function (object $f, Calls $call): void {
        $xml = ['Content-Type' => 'application/xml'];
        $listing = ['match' => 'list-type=2', 'headers' => $xml, 'body' => '<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><Name>bucket</Name><KeyCount>0</KeyCount><IsTruncated>false</IsTruncated></ListBucketResult>'];
        $denied = ['match' => 'list-type=2', 'status' => 403, 'headers' => $xml, 'body' => '<?xml version="1.0"?><Error><Code>AccessDenied</Code><Message>Access Denied.</Message></Error>'];
        $storage = fn (string $uuid): array => (array) DB::table('s3_storages')->where('uuid', $uuid)->first(['is_usable', 'secret']);

        // An S3 storage is usable only after a connection test.
        $new = ['name' => 'New', 'endpoint' => 'http://s3.example.com', 'bucket' => 'bucket', 'region' => 'eu', 'key' => 'key', 'secret' => 'secret', 'is_usable' => true];
        $call->outside(http: [$denied]);
        $call('POST', '/api/v1/s3-storages', $new, 422);
        expect(DB::table('s3_storages')->count())->toBe(2);
        $before = $storage('store-usable');
        $call('PATCH', '/api/v1/s3-storages/store-usable', ['secret' => 'wrong'], 422);
        expect($storage('store-usable'))->toBe($before);
        $call('PATCH', '/api/v1/s3-storages/store-broken', ['is_usable' => true], 422);
        expect($storage('store-broken')['is_usable'])->toBeFalse();
        $call->outside(http: [$listing]);
        $created = $call('POST', '/api/v1/s3-storages', $new, 201)['uuid'];
        expect($storage($created)['is_usable'])->toBeTrue();
        $call('PATCH', '/api/v1/s3-storages/store-usable', ['secret' => 'changed']);
        expect($storage('store-usable')['is_usable'])->toBeTrue()->and(Crypt::decryptString($storage('store-usable')['secret']))->toBe('changed');

        // A backup schedule can get only a usable storage.
        $schedule = "/api/v1/databases/{$f->database->uuid}/backups/store-schedule";
        $call('PATCH', $schedule, ['save_s3' => true, 's3_storage_uuid' => 'store-broken'], 422);
        expect(DB::table('scheduled_database_backup_s3_storage')->count())->toBe(0);
        $call('PATCH', $schedule, ['save_s3' => true, 's3_storage_uuid' => 'store-usable']);
        expect(DB::table('scheduled_database_backup_s3_storage')->count())->toBe(1);

        // A new private key must connect.
        $key = fn (): string => DB::table('private_keys')->where('id', DB::table('servers')->where('uuid', 'server-second')->value('private_key_id'))->value('uuid');
        $call->outside([['match' => '', 'exit_code' => 255, 'stderr' => 'Permission denied (publickey).']]);
        $call('PATCH', '/api/v1/servers/server-second', ['private_key_uuid' => 'store-second-key'], 422);
        expect($key())->toBe('store-key');
        $call->outside();
        $call('PATCH', '/api/v1/servers/server-second', ['private_key_uuid' => 'store-second-key'], 201);
        expect($key())->toBe('store-second-key');

        // A refused server also cancels the change of auto_apply.
        $applies = fn (): bool => (bool) DB::table('environment_config_links')->where('uuid', 'store-link')->value('auto_apply');
        $call('PATCH', '/api/v1/config/links/store-link', ['auto_apply' => true, 'server_uuid' => 'no-such-server'], 422);
        expect($applies())->toBeFalse();
        $call('PATCH', '/api/v1/config/links/store-link', ['auto_apply' => true]);
        expect($applies())->toBeTrue();

        // A cancelled deployment has one audit event.
        $deployment = function (string $uuid, StandaloneDocker $destination) use ($f): string {
            ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::create(['application_id' => $f->application->id, 'application_name' => $f->application->name, 'server_id' => $destination->server_id,
                'destination_id' => $destination->id, 'deployment_uuid' => $uuid, 'commit' => 'HEAD', 'status' => 'in_progress']));

            return $uuid;
        };
        $status = fn (string $uuid): string => ApplicationDeploymentQueue::query()->where('deployment_uuid', $uuid)->value('status');
        $cancelled = fn (): array => DB::table('audit_events')->where('event', 'like', '%.deployment.cancelled')->pluck('event')->all();
        $call('POST', '/api/v1/deployments/'.$deployment('dep-one', $f->destination).'/cancel');
        expect($status('dep-one'))->toBe('cancelled-by-user')->and($cancelled())->toBe(['api.deployment.cancelled']);

        // A destination leaves an application after its deployments are cancelled and its containers are stopped.
        $path = "/api/v1/applications/{$f->application->uuid}/destinations";
        $call('POST', $path, ['destination_uuid' => 'destination-second'], 201);
        $call('DELETE', '/api/v1/destinations/destination-second', null, 409);
        $deployment('dep-two', $f->attached);
        $deployment('dep-three', $f->destination);
        $attached = fn (): int => DB::table('additional_destinations')->where('application_id', $f->application->id)->count();
        $containers = ['match' => 'docker ps', 'stdout' => json_encode(['Names' => 'store-application-1', 'ID' => 'abc', 'Labels' => "coolify.applicationId={$f->application->id},coolify.pullRequestId=0"])];
        $call->mayLog('cannot stop the containers', 'cannot clean up cancelled deployment');
        $call->outside([$containers, ['match' => 'docker stop', 'exit_code' => 1, 'stderr' => 'no'], ['match' => 'docker rm', 'exit_code' => 1, 'stderr' => 'no']]);
        $call('DELETE', "$path/destination-second", null, 409);
        expect($attached())->toBe(1)->and($status('dep-two'))->toBe('cancelled-by-user');
        $call->outside([$containers]);
        $call('DELETE', "$path/destination-second");
        expect($attached())->toBe(0)->and($status('dep-three'))->toBe('in_progress');
    },
];
