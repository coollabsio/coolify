<?php

use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Str;

uses(RefreshDatabase::class);

beforeEach(function () {
    Queue::fake();
    config(['app.maintenance.driver' => 'file']);
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0], ['is_api_enabled' => true]));

    $this->team = Team::factory()->create();
    $user = User::factory()->create();
    $this->team->members()->attach($user->id, ['role' => 'owner']);

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::query()->where('server_id', $this->server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);

    $this->database = StandalonePostgresql::query()->create([
        'name' => 'image-validation-database',
        'image' => 'postgres:17-alpine',
        'postgres_password' => 'database-password',
        'environment_id' => $this->environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);

    $plainTextToken = Str::random(40);
    $token = $user->tokens()->create([
        'name' => 'image-validation-test',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => ['write'],
        'team_id' => $this->team->id,
    ]);
    $this->headers = ['Authorization' => 'Bearer '.$token->getKey().'|'.$plainTextToken];
});

$invalidImages = [
    'spaces and punctuation' => 'not a valid image name!!',
    'shell separator' => 'postgres:17-alpine; echo x',
    'ampersands' => 'foo && bar',
    'empty' => '',
];

test('update rejects an invalid database image', function (string $image) {
    $this->withHeaders($this->headers)
        ->patchJson("/api/v1/databases/{$this->database->uuid}", ['image' => $image])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('image');

    expect($this->database->fresh()->getRawOriginal('image'))->toBe('postgres:17-alpine');
})->with($invalidImages);

test('update saves a valid database image as sent', function (string $image) {
    $this->withHeaders($this->headers)
        ->patchJson("/api/v1/databases/{$this->database->uuid}", ['image' => $image])
        ->assertOk();

    expect($this->database->fresh()->getRawOriginal('image'))->toBe($image);
})->with([
    'tag' => 'postgres:16-alpine',
    'registry with port' => 'registry.example.com:5000/team/postgres:16',
    'digest' => 'postgres@sha256:'.str_repeat('a', 64),
]);

test('create rejects an invalid database image', function (string $image) {
    $this->withHeaders($this->headers)
        ->postJson('/api/v1/databases/postgresql', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'server_uuid' => $this->server->uuid,
            'image' => $image,
        ])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('image');

    expect(StandalonePostgresql::query()->count())->toBe(1);
})->with($invalidImages);
