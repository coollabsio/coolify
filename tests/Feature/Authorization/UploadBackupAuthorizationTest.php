<?php

use App\Actions\Database\StartDatabaseImport;
use App\Livewire\Project\Database\ImportForm;
use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use App\Support\DatabaseImport\UploadStorage;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\UploadedFile;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\File;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Once;
use Illuminate\Support\Str;
use Illuminate\Testing\TestResponse;
use Livewire\Livewire;

uses(RefreshDatabase::class);

afterEach(fn () => UploadStorage::measureDiskUsing(null));

beforeEach(function () {
    $this->withoutVite();

    Once::flush();

    config(['app.maintenance.driver' => 'file']);

    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0]));

    $this->team = Team::factory()->create();

    $this->admin = User::factory()->create();
    $this->admin->teams()->attach($this->team, ['role' => 'admin']);

    $this->member = User::factory()->create();
    $this->member->teams()->attach($this->team, ['role' => 'member']);

    $keyId = DB::table('private_keys')->insertGetId([
        'uuid' => (string) Str::uuid(),
        'name' => 'Test Key',
        'private_key' => 'test-key',
        'team_id' => $this->team->id,
        'created_at' => now(),
        'updated_at' => now(),
    ]);

    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => $keyId,
    ]);

    StandaloneDocker::withoutEvents(function () {
        $this->destination = StandaloneDocker::firstOrCreate(
            ['server_id' => $this->server->id, 'network' => 'coolify'],
            ['uuid' => (string) Str::uuid(), 'name' => 'test-docker']
        );
    });

    $this->project = Project::create([
        'uuid' => (string) Str::uuid(),
        'name' => 'Test Project',
        'team_id' => $this->team->id,
    ]);

    $this->environment = $this->project->environments()->first();

    $this->database = StandalonePostgresql::create([
        'uuid' => (string) Str::uuid(),
        'name' => 'Test DB',
        'postgres_user' => 'postgres',
        'postgres_password' => 'password',
        'postgres_db' => 'testdb',
        'image' => 'postgres:15',
        'status' => 'running',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
    ]);

    $this->application = Application::factory()->create([
        'uuid' => (string) Str::uuid(),
        'name' => 'Test App',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'status' => 'running',
    ]);

    $this->service = Service::create([
        'uuid' => (string) Str::uuid(),
        'name' => 'test-service',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'docker_compose_raw' => 'version: "3"',
    ]);

    $this->serviceDatabase = ServiceDatabase::create([
        'uuid' => (string) Str::uuid(),
        'name' => 'test-service-db',
        'service_id' => $this->service->id,
    ]);
});

// --- DatabasePolicy::uploadBackup (covers Standalone* databases) ---

test('admin can upload backup for standalone database', function () {
    expect($this->admin->can('uploadBackup', $this->database))->toBeTrue();
});

test('member cannot upload backup for standalone database', function () {
    expect($this->member->can('uploadBackup', $this->database))->toBeFalse();
});

// --- ApplicationPolicy::uploadBackup ---

test('admin can upload backup for application', function () {
    expect($this->admin->can('uploadBackup', $this->application))->toBeTrue();
});

test('member cannot upload backup for application', function () {
    expect($this->member->can('uploadBackup', $this->application))->toBeFalse();
});

// --- ServicePolicy::uploadBackup ---

test('admin can upload backup for service', function () {
    expect($this->admin->can('uploadBackup', $this->service))->toBeTrue();
});

test('member cannot upload backup for service', function () {
    expect($this->member->can('uploadBackup', $this->service))->toBeFalse();
});

// --- ServiceDatabasePolicy::uploadBackup (delegates to ServicePolicy) ---

test('admin can upload backup for service database', function () {
    expect($this->admin->can('uploadBackup', $this->serviceDatabase))->toBeTrue();
});

test('member cannot upload backup for service database', function () {
    expect($this->member->can('uploadBackup', $this->serviceDatabase))->toBeFalse();
});

// --- Cross-team isolation ---

test('user from different team cannot upload backup', function () {
    $otherTeam = Team::factory()->create();
    $otherUser = User::factory()->create();
    $otherUser->teams()->attach($otherTeam, ['role' => 'admin']);

    expect($otherUser->can('uploadBackup', $this->database))->toBeFalse();
    expect($otherUser->can('uploadBackup', $this->application))->toBeFalse();
    expect($otherUser->can('uploadBackup', $this->service))->toBeFalse();
    expect($otherUser->can('uploadBackup', $this->serviceDatabase))->toBeFalse();
});

// --- HTTP endpoint: POST /upload/backup/{uuid} ---

test('member gets 403 from POST /upload/backup and no file lands on disk', function () {
    $uploadDir = storage_path('app/upload/'.$this->database->uuid);
    if (File::exists($uploadDir)) {
        File::deleteDirectory($uploadDir);
    }

    $this->actingAs($this->member);
    session(['currentTeam' => $this->team]);

    $response = $this->withHeader('Accept', 'application/json')
        ->post(route('upload.backup', ['databaseUuid' => $this->database->uuid]));

    $response->assertForbidden();

    expect(File::exists($uploadDir.'/restore'))->toBeFalse();
});

test('user from different team gets 404 from POST /upload/backup and no file lands on disk', function () {
    $uploadDir = storage_path('app/upload/'.$this->database->uuid);
    if (File::exists($uploadDir)) {
        File::deleteDirectory($uploadDir);
    }

    $otherTeam = Team::factory()->create();
    $otherUser = User::factory()->create();
    $otherUser->teams()->attach($otherTeam, ['role' => 'admin']);

    $this->actingAs($otherUser);
    session(['currentTeam' => $otherTeam]);

    $response = $this->withHeader('Accept', 'application/json')
        ->post(route('upload.backup', ['databaseUuid' => $this->database->uuid]));

    $response->assertNotFound();
    $response->assertJsonMissing(['error' => 'You do not have permission for this database']);

    expect(File::exists($uploadDir.'/restore'))->toBeFalse();
});

test('unknown database uuid gets 404 from POST /upload/backup and no file lands on disk', function () {
    $unknownUuid = (string) Str::uuid();
    $uploadDir = storage_path('app/upload/'.$unknownUuid);
    if (File::exists($uploadDir)) {
        File::deleteDirectory($uploadDir);
    }

    $this->actingAs($this->admin);
    session(['currentTeam' => $this->team]);

    $response = $this->withHeader('Accept', 'application/json')
        ->post(route('upload.backup', ['databaseUuid' => $unknownUuid]));

    $response->assertNotFound();

    expect(File::exists($uploadDir.'/restore'))->toBeFalse();
});

test('admin gets 422 from POST /upload/backup when the declared total size exceeds the limit', function () {
    $this->actingAs($this->admin);
    session(['currentTeam' => $this->team]);

    $response = $this->withHeader('Accept', 'application/json')
        ->post(route('upload.backup', ['databaseUuid' => $this->database->uuid]), [
            'file' => UploadedFile::fake()->createWithContent('backup.sql', 'SELECT 1;'),
            'dzuuid' => (string) Str::uuid(),
            'dzchunkindex' => 0,
            'dztotalchunkcount' => 2,
            'dzchunksize' => 9,
            'dzchunkbyteoffset' => 0,
            'dztotalfilesize' => 10 * 1024 * 1024 * 1024 + 1,
        ]);

    $response->assertUnprocessable();
    $response->assertJsonPath('error', 'File exceeds maximum allowed size of 10 GiB.');
});

test('unauthenticated request is redirected to login', function () {
    $response = $this->post(route('upload.backup', ['databaseUuid' => $this->database->uuid]));

    $response->assertRedirect('/login');
});

// --- Uploads reserve their declared size on the disk ---

function postBackupChunk(mixed $test, string $databaseUuid, string $uploadId, int $declaredBytes = 1024, int $chunkIndex = 0): TestResponse
{
    return $test->withHeader('Accept', 'application/json')->post(route('upload.backup', ['databaseUuid' => $databaseUuid]), [
        'file' => UploadedFile::fake()->createWithContent('backup.sql', str_repeat('a', 1024)),
        'dzuuid' => $uploadId,
        'dzchunkindex' => $chunkIndex,
        'dztotalchunkcount' => 1000000,
        'dztotalfilesize' => $declaredBytes,
    ]);
}

test('backup upload chunks are refused after the declared size', function () {
    Storage::fake('local');
    $this->actingAs($this->admin);
    session(['currentTeam' => $this->team]);
    $uploadId = (string) Str::uuid();

    postBackupChunk($this, $this->database->uuid, $uploadId)->assertOk()->assertJson(['status' => true]);
    postBackupChunk($this, $this->database->uuid, $uploadId, chunkIndex: 1)->assertUnprocessable();

    expect(Storage::allFiles('chunks'))->toHaveCount(1);
});

test('a retried backup upload chunk counts only once', function () {
    Storage::fake('local');
    $this->actingAs($this->admin);
    session(['currentTeam' => $this->team]);
    $uploadId = (string) Str::uuid();

    postBackupChunk($this, $this->database->uuid, $uploadId, declaredBytes: 2048)->assertOk();
    postBackupChunk($this, $this->database->uuid, $uploadId, declaredBytes: 2048)->assertOk();
    postBackupChunk($this, $this->database->uuid, $uploadId, declaredBytes: 2048, chunkIndex: 1)->assertOk();
});

test('a first backup upload chunk larger than the declared size is refused', function () {
    Storage::fake('local');
    $this->actingAs($this->admin);
    session(['currentTeam' => $this->team]);

    postBackupChunk($this, $this->database->uuid, (string) Str::uuid(), declaredBytes: 1)->assertUnprocessable();

    expect(Storage::allFiles('chunks'))->toBeEmpty();
});

test('backup uploads are refused when the uploads of the team would pass the team limit', function () {
    Storage::fake('local');
    UploadStorage::measureDiskUsing(fn (): array => ['free' => 1024 ** 4, 'total' => 1024 ** 4]);
    $this->actingAs($this->admin);
    session(['currentTeam' => $this->team]);

    postBackupChunk($this, $this->database->uuid, (string) Str::uuid(), StartDatabaseImport::MAX_BYTES)->assertOk();
    postBackupChunk($this, $this->database->uuid, (string) Str::uuid(), StartDatabaseImport::MAX_BYTES)->assertOk();
    postBackupChunk($this, $this->database->uuid, (string) Str::uuid())->assertStatus(507);
});

test('a staged backup upload is not offered to a database of another team with the same uuid', function () {
    Storage::fake('local');
    $this->actingAs($this->admin);
    session(['currentTeam' => $this->team]);
    $this->withHeader('Accept', 'application/json')->post(route('upload.backup', ['databaseUuid' => $this->database->uuid]), [
        'file' => UploadedFile::fake()->createWithContent('backup.sql', "SELECT 1;\n"),
        'dzuuid' => (string) Str::uuid(),
        'dzchunkindex' => 0,
        'dztotalchunkcount' => 1,
        'dztotalfilesize' => 10,
    ])->assertOk()->assertJsonStructure(['mime_type']);
    $uuid = $this->database->uuid;
    $this->database->forceDelete();

    // The uuid is free again, so another team can get a database with it (for example through a server import).
    $otherTeam = Team::factory()->create();
    $otherAdmin = User::factory()->create();
    $otherAdmin->teams()->attach($otherTeam, ['role' => 'admin']);
    $otherServer = Server::factory()->create(['team_id' => $otherTeam->id, 'private_key_id' => $this->server->private_key_id]);
    $otherDestination = StandaloneDocker::where('server_id', $otherServer->id)->firstOrFail();
    $otherDatabase = StandalonePostgresql::create([
        'uuid' => $uuid,
        'name' => 'Other DB',
        'postgres_user' => 'postgres',
        'postgres_password' => 'password',
        'postgres_db' => 'other',
        'image' => 'postgres:15',
        'status' => 'running',
        'environment_id' => Project::factory()->create(['team_id' => $otherTeam->id])->environments()->first()->id,
        'destination_id' => $otherDestination->id,
        'destination_type' => $otherDestination->getMorphClass(),
    ]);
    $this->actingAs($otherAdmin);
    session(['currentTeam' => $otherTeam]);

    Livewire::test(ImportForm::class, ['resource' => $otherDatabase])
        ->call('selectUploadedFile', 'backup.sql')
        ->assertDispatched('error', 'The uploaded file was not found. Please upload it again.')
        ->assertSet('fileSource', null);
});
