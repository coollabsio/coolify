<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Database\Events\QueryExecuted;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0], ['is_api_enabled' => true]));

    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user->id, ['role' => 'owner']);
    session(['currentTeam' => $team]);

    $this->headers = [
        'Authorization' => 'Bearer '.$user->createToken('test-token', ['*'])->plainTextToken,
        'Content-Type' => 'application/json',
    ];

    $server = Server::factory()->create(['team_id' => $team->id]);
    $this->destination = StandaloneDocker::where('server_id', $server->id)->first();
    $this->server = $server;
    $project = Project::factory()->create(['team_id' => $team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $project->id]);

    $this->makeResource = fn (string $type) => match ($type) {
        'application' => Application::factory()->create([
            'environment_id' => $this->environment->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
        ]),
        'service' => Service::factory()->create([
            'server_id' => $this->server->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
            'environment_id' => $this->environment->id,
        ]),
        'database' => StandalonePostgresql::create([
            'name' => 'db',
            'postgres_user' => 'postgres',
            'postgres_password' => 'password',
            'postgres_db' => 'app',
            'image' => 'postgres:16',
            'environment_id' => $this->environment->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
        ]),
    };

    /**
     * Another request adds the same key after the existence check of this request and before its insert.
     */
    $this->addCompetingVariableBeforeInsert = function ($resource, bool $isPreview = false): void {
        $added = false;
        EnvironmentVariable::saving(function (EnvironmentVariable $variable) use (&$added, $resource, $isPreview) {
            if ($added || $variable->exists) {
                return;
            }
            $added = true;
            (new EnvironmentVariable)->forceFill([
                'uuid' => new_public_id(),
                'key' => $variable->key,
                'value' => 'from-other-request',
                'resourceable_type' => $resource->getMorphClass(),
                'resourceable_id' => $resource->id,
                'is_preview' => $isPreview,
            ])->saveQuietly();
        });
    };
});

test('a create that loses the race to another request gets 409', function (string $type, string $endpoint, bool $isPreview) {
    $resource = ($this->makeResource)($type);
    ($this->addCompetingVariableBeforeInsert)($resource, $isPreview);

    $payload = ['key' => 'DUP_0', 'value' => 'x'];
    if ($isPreview) {
        $payload['is_preview'] = true;
    }

    $this->withHeaders($this->headers)
        ->postJson("/api/v1/{$endpoint}/{$resource->uuid}/envs", $payload)
        ->assertStatus(409)
        ->assertJson(['message' => 'Environment variable already exists. Use PATCH request to update it.']);

    expect(EnvironmentVariable::where('resourceable_id', $resource->id)
        ->where('resourceable_type', $resource->getMorphClass())
        ->where('key', 'DUP_0')
        ->pluck('value')->all())->toBe(['from-other-request']);
})->with([
    'application' => ['application', 'applications', false],
    'application preview' => ['application', 'applications', true],
    'service' => ['service', 'services', false],
    'database' => ['database', 'databases', false],
]);

test('an application bulk upsert that loses the race updates the variable of the other request', function (bool $isPreview) {
    $resource = ($this->makeResource)('application');
    // The row of the other request is committed on its own connection, so a rollback to the savepoint of this request
    // must not remove it. Add it after the lookup in the transaction, before the savepoint starts.
    $testLevel = DB::transactionLevel();
    $added = false;
    DB::listen(function (QueryExecuted $query) use (&$added, $testLevel, $resource, $isPreview) {
        if ($added || DB::transactionLevel() !== $testLevel + 1 || ! str_starts_with($query->sql, 'select') || ! in_array('DUP_0', $query->bindings, true)) {
            return;
        }
        $added = true;
        (new EnvironmentVariable)->forceFill([
            'uuid' => new_public_id(),
            'key' => 'DUP_0',
            'value' => 'from-other-request',
            'resourceable_type' => $resource->getMorphClass(),
            'resourceable_id' => $resource->id,
            'is_preview' => $isPreview,
        ])->saveQuietly();
    });

    $this->withHeaders($this->headers)
        ->patchJson("/api/v1/applications/{$resource->uuid}/envs/bulk", [
            'data' => [['key' => 'DUP_0', 'value' => 'from-bulk', 'is_preview' => $isPreview]],
        ])
        ->assertStatus(201)
        ->assertJsonFragment(['key' => 'DUP_0']);

    expect($added)->toBeTrue()
        ->and(EnvironmentVariable::where('resourceable_id', $resource->id)
            ->where('resourceable_type', $resource->getMorphClass())
            ->where('key', 'DUP_0')
            ->get()->map(fn ($variable) => [$variable->value, (bool) $variable->is_preview])->all())
        ->toBe([['from-bulk', $isPreview]]);
})->with([
    'production' => [false],
    'preview' => [true],
]);
