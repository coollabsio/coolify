<?php

use App\Jobs\ValidateAndInstallServerJob;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use App\Services\ServerTransfer\ServerTransferCoverage;
use App\Services\ServerTransfer\ServerTransferExporter;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Schema;
use Illuminate\Support\Facades\Storage;
use Tests\Support\ServerTransferFixture;
use Tests\Support\ServerTransferSnapshot;
use Tests\TestCase;

uses(TestCase::class, RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Process::fake();
    Storage::fake('ssh-keys');
    Storage::fake('images');
    Queue::fake([ValidateAndInstallServerJob::class]);
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true, 'fqdn' => 'https://coolify-a.test']);

    $this->server = ServerTransferFixture::seed();

    $this->bundle = app(ServerTransferExporter::class)->export($this->server->fresh());
});

test('every model has a server transfer decision', function () {
    $models = collect(glob(app_path('Models/*.php')))
        ->map(fn (string $file) => 'App\\Models\\'.basename($file, '.php'))
        ->filter(fn (string $class) => is_subclass_of($class, Model::class) && ! (new ReflectionClass($class))->isAbstract());

    $undecided = $models
        ->reject(fn (string $class) => array_key_exists($class, ServerTransferCoverage::TRANSFERRED)
            || array_key_exists($class, ServerTransferCoverage::NOT_TRANSFERRED))
        ->values()->all();

    expect($undecided)->toBe([], 'Add these models to the server transfer (ServerTransferExporter/Importer and ServerTransferCoverage::TRANSFERRED), or to ServerTransferCoverage::NOT_TRANSFERRED with a reason.');
});

test('every column of a transferred model is in the bundle or has a reason why not', function (string $modelClass) {
    ['keys' => $exported, 'records' => $records] = ServerTransferFixture::bundleKeys($this->bundle, ServerTransferCoverage::TRANSFERRED[$modelClass], $modelClass);
    expect($records)->toBeGreaterThan(0, "The coverage fixture exports no {$modelClass}. Add a record of it to the beforeEach of this test.");

    $notExported = [...ServerTransferCoverage::ALWAYS_NOT_EXPORTED, ...array_keys(ServerTransferCoverage::NOT_EXPORTED_COLUMNS[$modelClass] ?? [])];
    $columns = Schema::getColumnListing((new $modelClass)->getTable());

    expect(array_values(array_diff($columns, $exported, $notExported)))
        ->toBe([], "These {$modelClass} columns are not in the transfer bundle. Export and import them (with a round-trip test), or add them to ServerTransferCoverage::NOT_EXPORTED_COLUMNS with a reason.")
        ->and(array_values(array_intersect(array_keys(ServerTransferCoverage::NOT_EXPORTED_COLUMNS[$modelClass] ?? []), $exported)))
        ->toBe([], "These {$modelClass} columns are exported, so remove them from ServerTransferCoverage::NOT_EXPORTED_COLUMNS.")
        ->and(array_values(array_diff(array_keys(ServerTransferCoverage::NOT_EXPORTED_COLUMNS[$modelClass] ?? []), $columns)))
        ->toBe([], "These {$modelClass} columns no longer exist, so remove them from ServerTransferCoverage::NOT_EXPORTED_COLUMNS.");
})->with(array_keys(ServerTransferCoverage::TRANSFERRED));

test('every exported value arrives unchanged on the target', function () {
    ServerTransferFixture::fuzz();
    $teamId = $this->server->team_id;
    $user = User::factory()->create();
    Team::find($teamId)->members()->attach($user->id, ['role' => 'owner']);
    session(['currentTeam' => Team::find($teamId)]);
    $token = $user->createToken('round-trip', ['*', 'read:sensitive'])->plainTextToken;
    $before = ServerTransferSnapshot::take($this->server->uuid);
    $bundle = app(ServerTransferExporter::class)->export($this->server->fresh());

    // The target has none of these rows. PostgreSQL checks foreign keys that are not deferrable even with
    // disableForeignKeyConstraints(), so the replica role turns them off there (the test user is a superuser).
    Schema::disableForeignKeyConstraints();
    if (DB::connection()->getDriverName() === 'pgsql') {
        DB::statement('SET session_replication_role = replica');
    }
    foreach (array_keys(ServerTransferCoverage::TRANSFERRED) as $class) {
        DB::table((new $class)->getTable())->delete();
    }
    foreach (['environment_integration_token', 'taggables', 'scheduled_database_backup_s3_storage', 'scheduled_volume_backup_s3_storage'] as $pivot) {
        DB::table($pivot)->delete();
    }
    if (DB::connection()->getDriverName() === 'pgsql') {
        DB::statement('SET session_replication_role = DEFAULT');
    }
    Schema::enableForeignKeyConstraints();
    Server::flushIdentityMap();

    $response = $this->withHeaders(['Authorization' => "Bearer {$token}", 'Accept' => 'application/json'])
        ->postJson('/api/v1/servers/import', ['bundle' => $bundle]);
    expect($response->status())->toBe(201, (string) $response->json('message'));

    $changedOnPurpose = [
        'last_online_at' => 'The import sets the status, which sets the time.',
        'GithubRunnerConfig.is_enabled' => 'The target disables the runners until the user enables them.',
        'ServerSetting.ssh_host_key_source' => 'The import marks a moved host key as transfer.',
        'LocalFileVolume.compose_status' => 'The import keeps only a known Compose status, and the fixture has a random one.',
        'S3Storage.is_usable' => 'The target tests the storage connection before it uses the storage.',
    ];
    expect(ServerTransferSnapshot::diff($before, ServerTransferSnapshot::take($this->server->uuid), $changedOnPurpose)['unexplained'])->toBe([]);
});
