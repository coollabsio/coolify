<?php

use App\Actions\Database\StartDatabaseImport;
use App\Http\Middleware\ApiAbility;
use App\Http\Middleware\EnsureTokenBelongsToCurrentTeamMember;
use App\Models\AuditEvent;
use App\Models\Environment;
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
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Str;
use Illuminate\Testing\TestResponse;
use Spatie\Activitylog\Models\Activity;

uses(RefreshDatabase::class);

afterEach(fn () => UploadStorage::measureDiskUsing(null));

beforeEach(function () {
    UploadStorage::measureDiskUsing(fn (): array => ['free' => 1024 ** 4, 'total' => 1024 ** 4]);
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);
    $this->token = $this->user->tokens()->create(['name' => 'imports', 'token' => hash('sha256', 'secret'), 'abilities' => ['write', 'read', 'deploy'], 'team_id' => $this->team->id]);
    $this->headers = ['Authorization' => 'Bearer '.$this->token->id.'|secret'];
    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->destination = StandaloneDocker::firstOrCreate(['server_id' => $this->server->id, 'network' => 'coolify'], ['uuid' => (string) Str::uuid(), 'name' => 'docker']);
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
});

test('validates standalone import source and hides foreign databases', function () {
    $database = StandalonePostgresql::create(['uuid' => (string) Str::uuid(), 'name' => 'db', 'postgres_user' => 'postgres', 'postgres_password' => 'password', 'postgres_db' => 'db', 'image' => 'postgres:17', 'status' => 'running', 'environment_id' => $this->environment->id, 'destination_id' => $this->destination->id, 'destination_type' => $this->destination->getMorphClass()]);

    $this->withHeaders($this->headers)->postJson("/api/v1/databases/{$database->uuid}/imports", ['source' => 'upload', 'path' => '../bad'])
        ->assertUnprocessable()->assertJsonValidationErrors(['upload_id', 'path']);

    $otherTeam = Team::factory()->create();
    $otherProject = Project::factory()->create(['team_id' => $otherTeam->id]);
    $otherEnvironment = Environment::factory()->create(['project_id' => $otherProject->id]);
    $foreign = StandalonePostgresql::create(['uuid' => (string) Str::uuid(), 'name' => 'foreign', 'postgres_user' => 'postgres', 'postgres_password' => 'password', 'postgres_db' => 'db', 'image' => 'postgres:17', 'status' => 'running', 'environment_id' => $otherEnvironment->id, 'destination_id' => $this->destination->id, 'destination_type' => $this->destination->getMorphClass()]);

    $this->withHeaders($this->headers)->postJson("/api/v1/databases/{$foreign->uuid}/imports", ['source' => 'server', 'path' => '/tmp/a.sql'])->assertNotFound();
});

test('requires write ability to start standalone import', function () {
    $database = StandalonePostgresql::create(['uuid' => (string) Str::uuid(), 'name' => 'db', 'postgres_user' => 'postgres', 'postgres_password' => 'password', 'postgres_db' => 'db', 'image' => 'postgres:17', 'status' => 'running', 'environment_id' => $this->environment->id, 'destination_id' => $this->destination->id, 'destination_type' => $this->destination->getMorphClass()]);
    $read = $this->user->createToken('read', ['read']);

    $this->withToken($read->plainTextToken)->postJson("/api/v1/databases/{$database->uuid}/imports", ['source' => 'server', 'path' => '/tmp/a.sql'])->assertForbidden();
});

test('audits a successfully queued standalone import', function () {
    $database = StandalonePostgresql::create(['uuid' => (string) Str::uuid(), 'name' => 'db', 'postgres_user' => 'postgres', 'postgres_password' => 'password', 'postgres_db' => 'db', 'image' => 'postgres:17', 'status' => 'running', 'environment_id' => $this->environment->id, 'destination_id' => $this->destination->id, 'destination_type' => $this->destination->getMorphClass()]);
    $activity = Activity::create(['log_name' => 'default', 'description' => 'queued', 'properties' => ['status' => 'queued']]);
    $action = Mockery::mock(StartDatabaseImport::class);
    $action->shouldReceive('handle')->once()->andReturn($activity);
    app()->instance(StartDatabaseImport::class, $action);

    $this->withHeaders($this->headers)
        ->postJson("/api/v1/databases/{$database->uuid}/imports", ['source' => 'server', 'path' => '/tmp/backup.sql'])
        ->assertAccepted();

    $event = AuditEvent::query()->where('event', 'api.database.import_started')->sole();

    expect($event->team_id)->toBe($this->team->id)
        ->and($event->resource_uuid)->toBe($database->uuid)
        ->and($event->resource_name)->toBe($database->name)
        ->and($event->metadata['source'])->toBe('server')
        ->and($event->metadata['activity_id'])->toBe($activity->id);
});

test('passes the replace existing option to a standalone database import', function () {
    $database = StandalonePostgresql::create(['uuid' => (string) Str::uuid(), 'name' => 'db', 'postgres_user' => 'postgres', 'postgres_password' => 'password', 'postgres_db' => 'db', 'image' => 'postgres:17', 'status' => 'running', 'environment_id' => $this->environment->id, 'destination_id' => $this->destination->id, 'destination_type' => $this->destination->getMorphClass()]);
    $activity = Activity::create(['log_name' => 'default', 'description' => 'queued', 'properties' => ['status' => 'queued']]);
    $action = Mockery::mock(StartDatabaseImport::class);
    $action->shouldReceive('handle')->once()->withArgs(fn ($resource, $source, $teamId) => $resource->is($database)
        && $source->replaceExisting === true
        && $teamId === $this->team->id)->andReturn($activity);
    app()->instance(StartDatabaseImport::class, $action);

    $this->withHeaders($this->headers)
        ->postJson("/api/v1/databases/{$database->uuid}/imports", [
            'source' => 'server',
            'path' => '/tmp/backup.dump',
            'replace_existing' => true,
        ])
        ->assertAccepted();
});

test('validates replace existing as a boolean', function () {
    $database = StandalonePostgresql::create(['uuid' => (string) Str::uuid(), 'name' => 'db', 'postgres_user' => 'postgres', 'postgres_password' => 'password', 'postgres_db' => 'db', 'image' => 'postgres:17', 'status' => 'running', 'environment_id' => $this->environment->id, 'destination_id' => $this->destination->id, 'destination_type' => $this->destination->getMorphClass()]);

    $this->withHeaders($this->headers)
        ->postJson("/api/v1/databases/{$database->uuid}/imports", [
            'source' => 'server',
            'path' => '/tmp/backup.dump',
            'replace_existing' => 'yes',
        ])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('replace_existing');
});

test('rejects unknown fields on standalone import', function () {
    $database = StandalonePostgresql::create(['uuid' => (string) Str::uuid(), 'name' => 'db', 'postgres_user' => 'postgres', 'postgres_password' => 'password', 'postgres_db' => 'db', 'image' => 'postgres:17', 'status' => 'running', 'environment_id' => $this->environment->id, 'destination_id' => $this->destination->id, 'destination_type' => $this->destination->getMorphClass()]);
    $activity = Activity::create(['log_name' => 'default', 'description' => 'queued', 'properties' => ['status' => 'queued']]);
    $action = Mockery::mock(StartDatabaseImport::class);
    $action->shouldReceive('handle')->andReturn($activity);
    app()->instance(StartDatabaseImport::class, $action);

    $this->withHeaders($this->headers)
        ->postJson("/api/v1/databases/{$database->uuid}/imports", [
            'source' => 'server',
            'path' => '/tmp/backup.sql',
            'unknown_field' => 'nope',
        ])
        ->assertUnprocessable()
        ->assertJsonPath('errors.unknown_field.0', 'This field is not allowed.');
});

test('returns only a team and resource scoped import activity', function () {
    $this->token->update(['abilities' => ['read', 'read:sensitive']]);
    $database = StandalonePostgresql::create(['uuid' => (string) Str::uuid(), 'name' => 'db', 'postgres_user' => 'postgres', 'postgres_password' => 'password', 'postgres_db' => 'db', 'image' => 'postgres:17', 'status' => 'running', 'environment_id' => $this->environment->id, 'destination_id' => $this->destination->id, 'destination_type' => $this->destination->getMorphClass()]);
    $activity = Activity::create(['log_name' => 'default', 'description' => json_encode([['order' => 1, 'output' => 'restored', 'type' => 'stdout']]), 'properties' => ['team_id' => $this->team->id, 'type_uuid' => $database->uuid, 'operation' => 'database_import', 'status' => 'finished', 'exitCode' => 0]]);

    $this->withHeaders($this->headers)->getJson("/api/v1/databases/{$database->uuid}/imports/{$activity->id}")
        ->assertOk()->assertJson(['id' => $activity->id, 'status' => 'finished', 'exit_code' => 0, 'output' => 'restored'])
        ->assertJsonMissingPath('command');

    $activity->properties = $activity->properties->merge(['team_id' => $this->team->id + 1]);
    $activity->save();
    $this->withHeaders($this->headers)->getJson("/api/v1/databases/{$database->uuid}/imports/{$activity->id}")->assertNotFound();
});

test('returns invalid token when the access token team is not a member team', function (string $method, string $path) {
    $this->withoutMiddleware([
        EnsureTokenBelongsToCurrentTeamMember::class,
        ApiAbility::class,
    ]);

    $database = StandalonePostgresql::create(['uuid' => (string) Str::uuid(), 'name' => 'db', 'postgres_user' => 'postgres', 'postgres_password' => 'password', 'postgres_db' => 'db', 'image' => 'postgres:17', 'status' => 'running', 'environment_id' => $this->environment->id, 'destination_id' => $this->destination->id, 'destination_type' => $this->destination->getMorphClass()]);
    $foreignTeam = Team::factory()->create();
    $plainTextToken = 'no-team';
    $token = $this->user->tokens()->create([
        'name' => 'imports-foreign-team',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => ['write', 'read'],
        'team_id' => $foreignTeam->id,
    ]);

    $this->withHeaders(['Authorization' => 'Bearer '.$token->id.'|'.$plainTextToken])
        ->{$method}(sprintf($path, $database->uuid))
        ->assertBadRequest()
        ->assertJson([
            'message' => 'Invalid token.',
            'docs' => 'https://coolify.io/docs/api-reference/authorization',
        ]);
})->with([
    'upload' => ['postJson', '/api/v1/databases/%s/imports/uploads'],
    'create' => ['postJson', '/api/v1/databases/%s/imports'],
    'show' => ['getJson', '/api/v1/databases/%s/imports/1'],
]);

test('restricts database import output to authorized sensitive readers', function (string $resourceType, string $role, array $abilities, bool $bypassAbilityMiddleware, int $expectedStatus, bool $canReadOutput) {
    $this->team->members()->updateExistingPivot($this->user->id, ['role' => $role]);
    $this->token->update(['abilities' => $abilities]);
    if ($bypassAbilityMiddleware) {
        $this->withoutMiddleware([ApiAbility::class, EnsureTokenBelongsToCurrentTeamMember::class]);
    }

    if ($resourceType === 'service') {
        $service = Service::factory()->create(['environment_id' => $this->environment->id, 'server_id' => $this->server->id, 'destination_id' => $this->destination->id, 'destination_type' => $this->destination->getMorphClass(), 'docker_compose_raw' => "services: {}\n"]);
        $database = ServiceDatabase::create(['name' => 'postgres', 'service_id' => $service->id, 'image' => 'postgres:17']);
        $url = "/api/v1/services/{$service->uuid}/databases/{$database->uuid}/imports";
    } else {
        $database = StandalonePostgresql::create(['name' => 'db', 'postgres_user' => 'postgres', 'postgres_password' => 'password', 'postgres_db' => 'db', 'image' => 'postgres:17', 'status' => 'running', 'environment_id' => $this->environment->id, 'destination_id' => $this->destination->id, 'destination_type' => $this->destination->getMorphClass()]);
        $url = "/api/v1/databases/{$database->uuid}/imports";
    }

    $privateOutput = 'ERROR: Key (token)=(private-api-token) already exists.';
    $activity = Activity::create([
        'log_name' => 'default',
        'description' => json_encode([['order' => 1, 'output' => $privateOutput, 'type' => 'stdout']]),
        'properties' => ['team_id' => $this->team->id, 'type_uuid' => $database->uuid, 'operation' => 'database_import', 'status' => 'error', 'exitCode' => 1],
    ]);

    $response = $this->withHeaders($this->headers)->getJson("{$url}/{$activity->id}")
        ->assertStatus($expectedStatus);

    if ($expectedStatus !== 200) {
        $response->assertDontSee($privateOutput);

        return;
    }

    $response->assertJsonPath('status', 'error')
        ->assertJsonPath('exit_code', 1)
        ->assertJsonPath('output', $canReadOutput ? $privateOutput : null);
    if (! $canReadOutput) {
        $response->assertDontSee($privateOutput);
    }

    $foreignTeam = Team::factory()->create();
    $activity->properties = $activity->properties->merge(['team_id' => $foreignTeam->id]);
    $activity->save();
    $this->withHeaders($this->headers)->getJson("{$url}/{$activity->id}")
        ->assertNotFound()->assertDontSee($privateOutput);
})->with(['standalone', 'service'])->with([
    'admin read only' => ['admin', ['read'], false, 200, false],
    'admin sensitive' => ['admin', ['read', 'read:sensitive'], false, 200, true],
    'owner root' => ['owner', ['root'], false, 200, true],
    'member read only' => ['member', ['read'], false, 200, false],
    'member legacy sensitive token' => ['member', ['read', 'read:sensitive'], false, 403, false],
    'member sensitive without ability middleware' => ['member', ['read', 'read:sensitive'], true, 200, false],
]);

test('refuses a chunked import upload whose declared total size exceeds the limit', function () {
    $database = StandalonePostgresql::create(['uuid' => (string) Str::uuid(), 'name' => 'db', 'postgres_user' => 'postgres', 'postgres_password' => 'password', 'postgres_db' => 'db', 'image' => 'postgres:17', 'status' => 'running', 'environment_id' => $this->environment->id, 'destination_id' => $this->destination->id, 'destination_type' => $this->destination->getMorphClass()]);
    $uploadId = (string) Str::uuid();

    $this->withHeaders($this->headers)->post("/api/v1/databases/{$database->uuid}/imports/uploads", [
        'upload_id' => $uploadId,
        'file' => UploadedFile::fake()->createWithContent('backup.sql', 'SELECT 1;'),
        'dzuuid' => $uploadId,
        'dzchunkindex' => 0,
        'dztotalchunkcount' => 2,
        'dzchunksize' => 9,
        'dzchunkbyteoffset' => 0,
        'dztotalfilesize' => StartDatabaseImport::MAX_BYTES + 1,
    ], ['Accept' => 'application/json'])
        ->assertUnprocessable()
        ->assertJsonPath('errors.file.0', 'The backup exceeds the 10 GiB limit.');
});

function postImportChunk(object $test, string $databaseUuid, string $uploadId, int $declaredBytes, int $totalChunks = 2, array $headers = [], int $chunkIndex = 0): TestResponse
{
    return $test->withHeaders($headers ?: $test->headers)->post("/api/v1/databases/{$databaseUuid}/imports/uploads", [
        'upload_id' => $uploadId,
        'file' => UploadedFile::fake()->createWithContent('backup.sql', str_repeat('a', 1024)),
        'dzchunkindex' => $chunkIndex,
        'dztotalchunkcount' => $totalChunks,
        'dztotalfilesize' => $declaredBytes,
    ], ['Accept' => 'application/json']);
}

test('refuses a new upload when the uploads of the team would use more than the team limit', function () {
    Storage::fake('local');
    $database = stagingTestDatabase($this);

    postImportChunk($this, $database->uuid, (string) Str::uuid(), StartDatabaseImport::MAX_BYTES)->assertOk();
    postImportChunk($this, $database->uuid, (string) Str::uuid(), StartDatabaseImport::MAX_BYTES)->assertOk();
    $chunks = Storage::allFiles('chunks');

    postImportChunk($this, $database->uuid, (string) Str::uuid(), 1024)->assertStatus(507);

    expect(Storage::allFiles('chunks'))->toBe($chunks);

    $otherTeam = Team::factory()->create();
    $otherUser = User::factory()->create();
    $otherTeam->members()->attach($otherUser, ['role' => 'owner']);
    $otherToken = $otherUser->tokens()->create(['name' => 'imports', 'token' => hash('sha256', 'other'), 'abilities' => ['write', 'read', 'deploy'], 'team_id' => $otherTeam->id]);
    $otherServer = Server::factory()->create(['team_id' => $otherTeam->id]);
    $otherDestination = StandaloneDocker::firstOrCreate(['server_id' => $otherServer->id, 'network' => 'coolify'], ['uuid' => (string) Str::uuid(), 'name' => 'docker']);
    $otherEnvironment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $otherTeam->id])->id]);
    $otherDatabase = StandalonePostgresql::create(['uuid' => (string) Str::uuid(), 'name' => 'db', 'postgres_user' => 'postgres', 'postgres_password' => 'password', 'postgres_db' => 'db', 'image' => 'postgres:17', 'status' => 'running', 'environment_id' => $otherEnvironment->id, 'destination_id' => $otherDestination->id, 'destination_type' => $otherDestination->getMorphClass()]);

    $this->app['auth']->forgetGuards();
    session(['currentTeam' => $otherTeam]);
    postImportChunk($this, $otherDatabase->uuid, (string) Str::uuid(), StartDatabaseImport::MAX_BYTES, headers: ['Authorization' => 'Bearer '.$otherToken->id.'|other'])->assertOk();
});

test('a finished upload gives its reservation back to the team', function () {
    Storage::fake('local');
    $database = stagingTestDatabase($this);

    postImportChunk($this, $database->uuid, (string) Str::uuid(), StartDatabaseImport::MAX_BYTES)->assertOk();
    postImportChunk($this, $database->uuid, (string) Str::uuid(), StartDatabaseImport::MAX_BYTES, totalChunks: 1)->assertCreated();

    postImportChunk($this, $database->uuid, (string) Str::uuid(), StartDatabaseImport::MAX_BYTES - 2048)->assertOk();
});

test('refuses a new upload that would leave less than a tenth of the disk free', function () {
    Storage::fake('local');
    UploadStorage::measureDiskUsing(fn (): array => ['free' => 15 * 1024 ** 3, 'total' => 100 * 1024 ** 3]);
    $database = stagingTestDatabase($this);

    postImportChunk($this, $database->uuid, (string) Str::uuid(), 6 * 1024 ** 3)->assertStatus(507);
    postImportChunk($this, $database->uuid, (string) Str::uuid(), 4 * 1024 ** 3)->assertOk();
});

test('refuses the chunks of an upload after its declared size', function () {
    Storage::fake('local');
    $database = stagingTestDatabase($this);
    $uploadId = (string) Str::uuid();

    postImportChunk($this, $database->uuid, $uploadId, 1024, totalChunks: 1000)->assertOk();

    $this->withHeaders($this->headers)->post("/api/v1/databases/{$database->uuid}/imports/uploads", [
        'upload_id' => $uploadId,
        'file' => UploadedFile::fake()->createWithContent('backup.sql', 'a'),
        'dzchunkindex' => 1,
        'dztotalchunkcount' => 1000,
        'dztotalfilesize' => 1024,
    ], ['Accept' => 'application/json'])->assertUnprocessable();

    expect(Storage::allFiles('chunks'))->toHaveCount(1);
});

test('counts a retried chunk of an upload only once', function () {
    Storage::fake('local');
    $database = stagingTestDatabase($this);
    $uploadId = (string) Str::uuid();

    postImportChunk($this, $database->uuid, $uploadId, 2048)->assertOk();
    postImportChunk($this, $database->uuid, $uploadId, 2048)->assertOk();
    postImportChunk($this, $database->uuid, $uploadId, 2048, chunkIndex: 1)->assertCreated()->assertJson(['size' => 2048]);
});

test('refuses the first chunk of an upload in more than one chunk without a declared total size', function () {
    Storage::fake('local');
    $database = stagingTestDatabase($this);

    postImportChunk($this, $database->uuid, (string) Str::uuid(), 0)
        ->assertUnprocessable()
        ->assertJsonPath('errors.dztotalfilesize.0', 'The total file size is required for an upload in more than one chunk.');
    postImportChunk($this, $database->uuid, (string) Str::uuid(), 0, totalChunks: 1)->assertCreated();

    expect(Storage::allFiles('chunks'))->toBeEmpty();
});

function stagingTestDatabase(object $test): StandalonePostgresql
{
    return StandalonePostgresql::create(['uuid' => (string) Str::uuid(), 'name' => 'db', 'postgres_user' => 'postgres', 'postgres_password' => 'password', 'postgres_db' => 'db', 'image' => 'postgres:17', 'status' => 'running', 'environment_id' => $test->environment->id, 'destination_id' => $test->destination->id, 'destination_type' => $test->destination->getMorphClass()]);
}

test('does not join the chunks of two uploads that send the same dzuuid', function () {
    Storage::fake('local');
    $database = stagingTestDatabase($this);
    $sharedChunkId = (string) Str::uuid();
    $chunk = fn (string $uploadId, int $index): array => [
        'upload_id' => $uploadId,
        'file' => UploadedFile::fake()->createWithContent('backup.sql', "SELECT {$index};\n"),
        'dzuuid' => $sharedChunkId,
        'dzchunkindex' => $index,
        'dztotalchunkcount' => 2,
        'dztotalfilesize' => 20,
    ];

    $this->withHeaders($this->headers)->post("/api/v1/databases/{$database->uuid}/imports/uploads", $chunk((string) Str::uuid(), 0), ['Accept' => 'application/json'])->assertOk();
    $this->withHeaders($this->headers)->post("/api/v1/databases/{$database->uuid}/imports/uploads", $chunk((string) Str::uuid(), 1), ['Accept' => 'application/json'])
        ->assertOk()
        ->assertJsonMissingPath('filename');

    expect(Storage::allFiles('upload/imports'))->toBeEmpty();
});

test('treats a chunk of another upload protocol as one complete file', function () {
    Storage::fake('local');
    $database = stagingTestDatabase($this);
    $uploadId = (string) Str::uuid();

    $this->withHeaders($this->headers)->post("/api/v1/databases/{$database->uuid}/imports/uploads", [
        'upload_id' => $uploadId,
        'file' => UploadedFile::fake()->createWithContent('backup.sql', "SELECT 1;\n"),
        'resumableIdentifier' => (string) Str::uuid(),
        'resumableChunkNumber' => 1,
        'resumableTotalChunks' => 1000,
    ], ['Accept' => 'application/json'])->assertCreated();

    expect(Storage::allFiles('chunks'))->toBeEmpty()
        ->and(Storage::exists("upload/imports/{$this->team->id}/{$database->uuid}/{$uploadId}/restore"))->toBeTrue();
});

test('keeps only the 3 newest staged uploads of the database', function () {
    Storage::fake('local');
    $database = stagingTestDatabase($this);
    $old = [];
    foreach ([1, 2, 3] as $minutesAgo) {
        $directory = "upload/imports/{$this->team->id}/{$database->uuid}/".Str::uuid();
        Storage::put("{$directory}/restore", 'old');
        touch(Storage::path($directory), now()->subMinutes($minutesAgo)->getTimestamp());
        $old[$minutesAgo] = $directory;
    }
    $uploadId = (string) Str::uuid();

    $this->withHeaders($this->headers)->post("/api/v1/databases/{$database->uuid}/imports/uploads", [
        'upload_id' => $uploadId,
        'file' => UploadedFile::fake()->createWithContent('backup.sql', "SELECT 1;\n"),
    ], ['Accept' => 'application/json'])->assertCreated();

    expect(Storage::exists("upload/imports/{$this->team->id}/{$database->uuid}/{$uploadId}/restore"))->toBeTrue()
        ->and(Storage::exists($old[1]))->toBeTrue()
        ->and(Storage::exists($old[2]))->toBeTrue()
        ->and(Storage::exists($old[3]))->toBeFalse();
});

test('does not delete the staged uploads of another database', function () {
    Storage::fake('local');
    $database = stagingTestDatabase($this);
    $other = [];
    foreach ([1, 2, 3] as $minutesAgo) {
        $directory = "upload/imports/{$this->team->id}/".Str::uuid().'/'.Str::uuid();
        Storage::put("{$directory}/restore", 'other database');
        touch(Storage::path($directory), now()->subMinutes($minutesAgo)->getTimestamp());
        $other[] = $directory;
    }

    $this->withHeaders($this->headers)->post("/api/v1/databases/{$database->uuid}/imports/uploads", [
        'upload_id' => (string) Str::uuid(),
        'file' => UploadedFile::fake()->createWithContent('backup.sql', "SELECT 1;\n"),
    ], ['Accept' => 'application/json'])->assertCreated();

    foreach ($other as $directory) {
        expect(Storage::exists("{$directory}/restore"))->toBeTrue();
    }
});

test('never deletes the upload that it just staged', function () {
    Storage::fake('local');
    $database = stagingTestDatabase($this);
    foreach ([1, 2, 3] as $minutesAhead) {
        $directory = "upload/imports/{$this->team->id}/{$database->uuid}/".Str::uuid();
        Storage::put("{$directory}/restore", 'other');
        touch(Storage::path($directory), now()->addMinutes($minutesAhead)->getTimestamp());
    }
    $uploadId = (string) Str::uuid();

    $this->withHeaders($this->headers)->post("/api/v1/databases/{$database->uuid}/imports/uploads", [
        'upload_id' => $uploadId,
        'file' => UploadedFile::fake()->createWithContent('backup.sql', "SELECT 1;\n"),
    ], ['Accept' => 'application/json'])->assertCreated();

    expect(Storage::exists("upload/imports/{$this->team->id}/{$database->uuid}/{$uploadId}/restore"))->toBeTrue()
        ->and(Storage::directories("upload/imports/{$this->team->id}/{$database->uuid}"))->toHaveCount(3);
});

test('a new upload with the upload_id of a finished upload counts against the team limit', function () {
    Storage::fake('local');
    $database = stagingTestDatabase($this);
    $uploadId = (string) Str::uuid();

    postImportChunk($this, $database->uuid, $uploadId, StartDatabaseImport::MAX_BYTES, totalChunks: 1)->assertCreated();
    postImportChunk($this, $database->uuid, $uploadId, StartDatabaseImport::MAX_BYTES)->assertOk();

    postImportChunk($this, $database->uuid, (string) Str::uuid(), StartDatabaseImport::MAX_BYTES)->assertStatus(507);
});
