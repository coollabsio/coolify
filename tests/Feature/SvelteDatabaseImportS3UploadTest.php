<?php

use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use App\Support\DatabaseImport\DatabaseImportS3Upload;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Once;
use Illuminate\Support\Str;

uses(RefreshDatabase::class);

/**
 * The upload of a backup to the upload storage of the instance in the Svelte import form
 * (DatabaseImportController s3-upload/start, complete, abort, and the run with the source s3-upload).
 */
beforeEach(function () {
    Storage::fake();
    Once::flush();
    Server::flushIdentityMap();
    Team::factory()->create(['id' => 0]);
    $this->settings = InstanceSettings::forceCreate(['id' => 0, 'disable_two_step_confirmation' => true]);

    $this->team = Team::factory()->create(['show_boarding' => false]);
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner, ['role' => 'owner']);
    $this->member = User::factory()->create();
    $this->team->members()->attach($this->member, ['role' => 'member']);

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::firstOrCreate(['server_id' => $server->id, 'network' => 'coolify'], ['uuid' => (string) Str::uuid(), 'name' => 'docker']);
    $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $this->team->id])->id]);
    $database = fn (string $name) => StandalonePostgresql::create([
        'uuid' => (string) Str::uuid(),
        'name' => $name,
        'postgres_user' => 'postgres',
        'postgres_password' => 'password',
        'postgres_db' => 'db',
        'image' => 'postgres:17',
        'status' => 'running',
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $this->database = $database('db');
    $this->otherDatabase = $database('other-db');
});

function signInForImport(User $user, Team $team): void
{
    test()->actingAs($user);
    session(['currentTeam' => $team]);
}

function svelteImportUrl(StandalonePostgresql $database, string $path = ''): string
{
    return "/resources/database-import/database/{$database->uuid}{$path}";
}

function configureUploadStorage(InstanceSettings $settings): S3Storage
{
    $storage = S3Storage::create([
        'name' => 'Uploads', 'region' => 'us-east-1', 'key' => 'key', 'secret' => 'secret', 'bucket' => 'uploads',
        'endpoint' => 'https://s3.example.com', 'is_usable' => true, 'team_id' => 0,
    ]);
    $settings->update(['upload_s3_storage_id' => $storage->id]);
    Once::flush();

    return $storage;
}

/**
 * A staged upload of the database. The storage id names no storage, so discarding it only deletes the marker.
 */
function stageS3ImportUpload(int $teamId, StandalonePostgresql $database): string
{
    $uploadId = (string) Str::uuid();
    Storage::put(DatabaseImportS3Upload::MARKER_DIRECTORY."/{$teamId}/{$uploadId}.json", json_encode([
        'team_id' => $teamId,
        'upload_id' => $uploadId,
        'storage_id' => 999,
        'key' => DatabaseImportS3Upload::KEY_PREFIX."{$teamId}/{$database->uuid}/{$uploadId}/backup.sql",
        'multipart_upload_id' => 'multipart',
        'resource_uuid' => $database->uuid,
        'name' => 'backup.sql',
        'size' => 100,
    ]));

    return $uploadId;
}

function s3ImportMarkerExists(int $teamId, string $uploadId): bool
{
    return Storage::exists(DatabaseImportS3Upload::MARKER_DIRECTORY."/{$teamId}/{$uploadId}.json");
}

test('the form uploads to the instance upload storage only when the admin selected one', function () {
    signInForImport($this->owner, $this->team);

    $this->getJson(svelteImportUrl($this->database))->assertOk()->assertJsonPath('form.uploadsToS3', false);

    configureUploadStorage($this->settings);

    $this->getJson(svelteImportUrl($this->database))->assertOk()->assertJsonPath('form.uploadsToS3', true);
});

test('an upload to the upload storage is refused when the instance has none', function () {
    signInForImport($this->owner, $this->team);

    $this->postJson(svelteImportUrl($this->database, '/s3-upload/start'), ['filename' => 'backup.sql', 'size' => 100])
        ->assertOk()
        ->assertJsonMissingPath('uploadId')
        ->assertJsonPath('toasts.0.description', 'Uploads to an S3 storage are not enabled on this instance.');
});

test('an upload of a file type that the import does not read is refused before it starts', function () {
    configureUploadStorage($this->settings);
    signInForImport($this->owner, $this->team);

    $this->postJson(svelteImportUrl($this->database, '/s3-upload/start'), ['filename' => 'backup.exe', 'size' => 100])
        ->assertOk()
        ->assertJsonMissingPath('uploadId')
        ->assertJsonPath('toasts.0.type', 'error');

    expect(Storage::allFiles(DatabaseImportS3Upload::MARKER_DIRECTORY))->toBe([]);
});

test('an upload of another database cannot be completed or aborted through this database', function () {
    signInForImport($this->owner, $this->team);
    $uploadId = stageS3ImportUpload($this->team->id, $this->otherDatabase);

    $this->postJson(svelteImportUrl($this->database, '/s3-upload/complete'), ['uploadId' => $uploadId])
        ->assertOk()
        ->assertJsonPath('toasts.0.description', 'The upload was not found. Please upload the file again.');
    $this->postJson(svelteImportUrl($this->database, '/s3-upload/abort'), ['uploadId' => $uploadId])->assertOk();

    expect(s3ImportMarkerExists($this->team->id, $uploadId))->toBeTrue();
});

test('aborting an upload of the database deletes it', function () {
    signInForImport($this->owner, $this->team);
    $uploadId = stageS3ImportUpload($this->team->id, $this->database);

    $this->postJson(svelteImportUrl($this->database, '/s3-upload/abort'), ['uploadId' => $uploadId])->assertOk();

    expect(s3ImportMarkerExists($this->team->id, $uploadId))->toBeFalse();
});

test('a new upload discards the previous upload of the form', function () {
    signInForImport($this->owner, $this->team);
    $previous = stageS3ImportUpload($this->team->id, $this->database);

    $this->postJson(svelteImportUrl($this->database, '/s3-upload/start'), ['filename' => 'backup.sql', 'size' => 100, 'previousUploadId' => $previous])
        ->assertOk();

    expect(s3ImportMarkerExists($this->team->id, $previous))->toBeFalse();
});

test('a member with read access cannot start, complete, or abort an upload', function (string $path) {
    configureUploadStorage($this->settings);
    $uploadId = stageS3ImportUpload($this->team->id, $this->database);
    signInForImport($this->member, $this->team);

    $this->postJson(svelteImportUrl($this->database, $path), ['filename' => 'backup.sql', 'size' => 100, 'uploadId' => $uploadId])
        ->assertForbidden();

    expect(s3ImportMarkerExists($this->team->id, $uploadId))->toBeTrue();
})->with(['/s3-upload/start', '/s3-upload/complete', '/s3-upload/abort']);

test('a user of another team does not find the database', function () {
    $stranger = User::factory()->create();
    $strangerTeam = Team::factory()->create(['show_boarding' => false]);
    $strangerTeam->members()->attach($stranger, ['role' => 'owner']);
    $uploadId = stageS3ImportUpload($this->team->id, $this->database);
    signInForImport($stranger, $strangerTeam);

    $this->postJson(svelteImportUrl($this->database, '/s3-upload/abort'), ['uploadId' => $uploadId])->assertNotFound();

    expect(s3ImportMarkerExists($this->team->id, $uploadId))->toBeTrue();
});

test('an import from the upload storage needs a completed upload of the database', function () {
    signInForImport($this->owner, $this->team);
    $uploadId = stageS3ImportUpload($this->team->id, $this->otherDatabase);

    $this->postJson(svelteImportUrl($this->database, '/run'), ['source' => 's3-upload', 'uploadId' => $uploadId])
        ->assertOk()
        ->assertJsonMissingPath('activityId')
        ->assertJsonPath('toasts.0.description', 'The uploaded file was not found. Please upload it again.');
});
