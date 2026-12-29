<?php

use App\Jobs\ServerStorageSaveJob;
use App\Livewire\Project\CloneMe;
use App\Livewire\Project\Shared\ResourceOperations;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Str;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->updateOrCreate(['id' => 0], ['is_api_enabled' => true]));
    Queue::fake([ServerStorageSaveJob::class]);
    $this->user = User::factory()->create();
    $this->team = Team::factory()->create();
    $this->user->teams()->attach($this->team, ['role' => 'owner']);
    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->destination = $this->server->standaloneDockers()->firstOrFail();
    $this->environment = Environment::factory()->create([
        'project_id' => Project::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
});

function cloneFileStorageSource(string $type, Environment $environment, $destination): Application|StandalonePostgresql
{
    $attributes = [
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ];

    return $type === 'application'
        ? Application::factory()->create($attributes)
        : StandalonePostgresql::create($attributes + [
            'name' => 'pg',
            'image' => 'postgres:16-alpine',
            'postgres_user' => 'postgres',
            'postgres_password' => 'password',
            'postgres_db' => 'postgres',
        ]);
}

function addFileStorage($resource, string $fsPath): LocalFileVolume
{
    return LocalFileVolume::create([
        'fs_path' => $fsPath,
        'mount_path' => '/etc/app/site.conf',
        'content' => 'source config',
        'resource_id' => $resource->id,
        'resource_type' => $resource->getMorphClass(),
    ]);
}

it('gives the file mount of a cloned resource its own file in the directory of the clone', function (string $type) {
    $source = cloneFileStorageSource($type, $this->environment, $this->destination);
    $sourceFile = addFileStorage($source, $source->workdir().'/conf/site.conf');

    Livewire::test(ResourceOperations::class, ['resource' => $source])
        ->call('cloneTo', $this->destination->uuid);

    $clone = $source::query()->whereKeyNot($source->id)->sole();
    $cloneFile = $clone->fileStorages()->sole();

    expect($cloneFile->fs_path)->toBe($clone->workdir().'/conf/site.conf')
        ->and($cloneFile->content)->toBe('source config')
        ->and($cloneFile->uuid)->not->toBe($sourceFile->uuid)
        ->and($sourceFile->fresh()->fs_path)->toBe($source->workdir().'/conf/site.conf');
    Queue::assertPushed(ServerStorageSaveJob::class, fn ($job) => $job->localFileVolume->is($cloneFile));
})->with(['application', 'database']);

it('keeps a file mount path outside the directory of the source when it clones the resource', function () {
    $source = cloneFileStorageSource('application', $this->environment, $this->destination);
    addFileStorage($source, '/srv/shared/site.conf');

    Livewire::test(ResourceOperations::class, ['resource' => $source])
        ->call('cloneTo', $this->destination->uuid);

    $clone = Application::query()->whereKeyNot($source->id)->sole();

    expect($clone->fileStorages()->sole()->fs_path)->toBe('/srv/shared/site.conf');
});

it('gives the file mount of a database its own file when the environment is cloned', function () {
    $source = cloneFileStorageSource('database', $this->environment, $this->destination);
    addFileStorage($source, $source->workdir().'/conf/site.conf');

    Livewire::test(CloneMe::class, [
        'project_uuid' => $this->environment->project->uuid,
        'environment_uuid' => $this->environment->uuid,
    ])
        ->set('selectedDestination', $this->destination->uuid)
        ->set('newName', 'cloned-env')
        ->call('clone', 'environment')
        ->assertHasNoErrors();

    $clone = StandalonePostgresql::query()->whereKeyNot($source->id)->sole();

    expect($clone->fileStorages()->sole()->fs_path)->toBe($clone->workdir().'/conf/site.conf');
});

it('gives the file mount of a database its own file when the database is cloned through the API', function () {
    $plainTextToken = Str::random(40);
    $token = $this->user->tokens()->create([
        'name' => 'clone-test',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => ['*'],
        'team_id' => $this->team->id,
    ]);
    $source = cloneFileStorageSource('database', $this->environment, $this->destination);
    addFileStorage($source, $source->workdir().'/conf/site.conf');

    $this->app['auth']->forgetGuards();

    $this->withToken($token->getKey().'|'.$plainTextToken)
        ->postJson("/api/v1/databases/{$source->uuid}/clone", ['destination_uuid' => $this->destination->uuid])
        ->assertCreated();

    $clone = StandalonePostgresql::query()->whereKeyNot($source->id)->sole();

    expect($clone->fileStorages()->sole()->fs_path)->toBe($clone->workdir().'/conf/site.conf');
});

it('clones a database of a coolify.json through the API as a database that the file does not manage', function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0], ['is_api_enabled' => true]));
    $token = $this->user->createToken('clone-test', ['*'], null, $this->team->id)->plainTextToken;
    $source = cloneFileStorageSource('database', $this->environment, $this->destination);
    $source->forceFill(['config_key' => 'main-db'])->save();
    $this->app['auth']->forgetGuards();

    $this->withToken($token)
        ->postJson("/api/v1/databases/{$source->uuid}/clone", ['destination_uuid' => $this->destination->uuid])
        ->assertCreated();

    expect(StandalonePostgresql::query()->whereKeyNot($source->id)->sole()->config_key)->toBeNull()
        ->and($source->fresh()->config_key)->toBe('main-db');
});

it('exports the replaced variable of a database cloned through the API without the reference of the source', function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0], ['is_api_enabled' => true]));
    $token = $this->user->createToken('clone-test', ['*'], null, $this->team->id)->plainTextToken;
    $source = cloneFileStorageSource('database', $this->environment, $this->destination);
    $source->forceFill(['config_key' => 'main-db'])->save();
    $source->environment_variables()->create([
        'key' => 'UPSTREAM_URL',
        'value' => 'postgres://db:5432/app',
        'config_meta' => ['form' => 'ref', 'ref' => 'resource.db.internal_url'],
    ]);
    $this->app['auth']->forgetGuards();

    $cloneUuid = $this->withToken($token)
        ->postJson("/api/v1/databases/{$source->uuid}/clone", ['destination_uuid' => $this->destination->uuid, 'name' => 'copied-db'])
        ->assertCreated()
        ->json('uuid');
    $this->withToken($token)
        ->patchJson("/api/v1/databases/{$cloneUuid}/envs", ['key' => 'UPSTREAM_URL', 'value' => 'postgres://other:5432/app'])
        ->assertSuccessful();
    $resources = $this->withToken($token)
        ->getJson("/api/v1/environments/{$this->environment->uuid}/config/export")
        ->assertOk()
        ->json('resources');

    expect($resources['copied-db']['env']['UPSTREAM_URL'])->toBe(['required' => true])
        ->and($resources['main-db']['env']['UPSTREAM_URL'])->toBe(['ref' => 'resource.db.internal_url']);
});
