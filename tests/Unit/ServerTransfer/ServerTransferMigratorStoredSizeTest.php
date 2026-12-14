<?php

use App\Jobs\MigrateServerToInstanceJob;
use App\Jobs\ValidateAndInstallServerJob;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Services\ServerTransfer\ServerTransferMigrator;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Sleep;
use Tests\TestCase;

uses(TestCase::class, RefreshDatabase::class);

/** The server row of every server is loaded by each scheduler run, so the stored transfer state must stay small. */
const TRANSFER_STATE_MAX_STORED_BYTES = 65536;

beforeEach(function () {
    Process::fake();
    Storage::fake('ssh-keys');
    Queue::fake([ValidateAndInstallServerJob::class]);
    Sleep::fake();
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true, 'fqdn' => 'https://coolify-a.test']);

    $team = Team::factory()->create();
    $this->server = Server::factory()->create([
        'team_id' => $team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id,
        'ip' => '10.88.0.11',
    ]);
});

function storedServerMetadataBytes(Server $server): int
{
    return strlen((string) DB::table('servers')->where('id', $server->id)->value('server_metadata'));
}

test('a failed transfer check keeps the stored transfer state small when the target sends large checks', function () {
    Queue::fake();
    $text = str_repeat('é', 20000);
    Http::fake(['*/api/v1/servers/import/check*' => Http::response([
        'message' => $text,
        'checks' => array_fill(0, 500, ['label' => $text, 'ok' => false, 'message' => $text]),
    ], 422)]);

    expect(fn () => app(ServerTransferMigrator::class)->start($this->server, 'https://8.8.8.8', 'token'))
        ->toThrow(RuntimeException::class);

    $migration = data_get($this->server->fresh()->server_metadata, 'migration');
    expect($migration['status'])->toBe('failed')
        ->and($migration['error'])->toStartWith('5')
        ->and(storedServerMetadataBytes($this->server))->toBeLessThanOrEqual(TRANSFER_STATE_MAX_STORED_BYTES);
});

test('a failed transfer job keeps the stored transfer state small when the target sends a large error', function () {
    Http::fake(['*' => Http::response(['message' => str_repeat('é', 500000)], 422)]);

    (new MigrateServerToInstanceJob($this->server, 'https://8.8.8.8', 'token'))
        ->handle(app(ServerTransferMigrator::class));

    $migration = data_get($this->server->fresh()->server_metadata, 'migration');
    expect($migration['status'])->toBe('failed')
        ->and($migration['error'])->toContain('HTTP 422')
        ->and(storedServerMetadataBytes($this->server))->toBeLessThanOrEqual(TRANSFER_STATE_MAX_STORED_BYTES);
});

test('a finished transfer keeps the stored transfer state small when the target sends many warnings and checklist items', function () {
    $text = str_repeat('é', 5000);
    Http::fake([
        'https://8.8.8.8/api/v1/servers/import' => Http::response([
            'server_uuid' => $this->server->uuid,
            'claimed' => true,
            'warnings' => array_map(fn (int $i) => "{$i}{$text}", range(1, 300)),
            'checklist' => array_fill(0, 300, $text),
        ], 201),
    ]);

    (new MigrateServerToInstanceJob($this->server, 'https://8.8.8.8', 'token'))
        ->handle(app(ServerTransferMigrator::class));

    $server = $this->server->fresh();
    expect(data_get($server->server_metadata, 'migration.status'))->toBe('succeeded')
        ->and($server->isTransferredAway())->toBeTrue()
        ->and(storedServerMetadataBytes($server))->toBeLessThanOrEqual(TRANSFER_STATE_MAX_STORED_BYTES);
});
