<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0], ['is_api_enabled' => true]));

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);

    session(['currentTeam' => $this->team]);

    $this->token = $this->user->createToken('test-token', ['*']);
    $this->bearerToken = $this->token->plainTextToken;

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->first();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);

    $this->headers = [
        'Authorization' => 'Bearer '.$this->bearerToken,
        'Content-Type' => 'application/json',
    ];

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
            'name' => 'par-c-db',
            'postgres_user' => 'postgres',
            'postgres_password' => 'password',
            'postgres_db' => 'app',
            'image' => 'postgres:16',
            'environment_id' => $this->environment->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
        ]),
    };

    $this->makeVariable = fn ($resource, string $key, array $attributes = []) => EnvironmentVariable::create([
        'key' => $key,
        'value' => 'value',
        'resourceable_type' => $resource->getMorphClass(),
        'resourceable_id' => $resource->id,
        'is_preview' => false,
        ...$attributes,
    ]);
});

describe('deleting a Compose-used environment variable through the API', function () {
    test('reserves a variable that the service Compose file uses', function () {
        $compose = "services:\n  web:\n    image: nginx\n    environment:\n      PAR_C_USED: \${PAR_C_USED}\n";
        $service = Service::factory()->create([
            'server_id' => $this->server->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
            'environment_id' => $this->environment->id,
            'docker_compose_raw' => $compose,
            'docker_compose' => $compose,
        ]);
        $env = ($this->makeVariable)($service, 'PAR_C_USED');

        $this->withHeaders($this->headers)
            ->deleteJson("/api/v1/services/{$service->uuid}/envs/{$env->uuid}")
            ->assertStatus(422);

        expect(EnvironmentVariable::find($env->id))->not->toBeNull();
    });

    test('reserves a variable that the Compose application file uses', function () {
        $compose = "services:\n  web:\n    image: nginx\n    environment:\n      PAR_C_USED: \${PAR_C_USED}\n";
        $application = Application::factory()->create([
            'environment_id' => $this->environment->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
            'build_pack' => 'dockercompose',
            'docker_compose_raw' => $compose,
            'docker_compose' => $compose,
        ]);
        $env = ($this->makeVariable)($application, 'PAR_C_USED');

        $this->withHeaders($this->headers)
            ->deleteJson("/api/v1/applications/{$application->uuid}/envs/{$env->uuid}")
            ->assertStatus(422);

        expect(EnvironmentVariable::find($env->id))->not->toBeNull();
    });

    test('still deletes a duplicate row of a Compose-used variable', function () {
        $compose = "services:\n  web:\n    image: nginx\n    environment:\n      PAR_C_USED: \${PAR_C_USED}\n";
        $service = Service::factory()->create([
            'server_id' => $this->server->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
            'environment_id' => $this->environment->id,
            'docker_compose_raw' => $compose,
            'docker_compose' => $compose,
        ]);
        $first = ($this->makeVariable)($service, 'PAR_C_USED');
        $duplicateId = DB::table('environment_variables')->insertGetId([
            'uuid' => new_public_id(),
            'key' => 'PAR_C_USED',
            'value' => Crypt::encryptString('value'),
            'resourceable_type' => $service->getMorphClass(),
            'resourceable_id' => $service->id,
            'is_preview' => false,
            'created_at' => now(),
            'updated_at' => now(),
        ]);
        $duplicate = EnvironmentVariable::findOrFail($duplicateId);

        $this->withHeaders($this->headers)
            ->deleteJson("/api/v1/services/{$service->uuid}/envs/{$duplicate->uuid}")
            ->assertOk();

        expect(EnvironmentVariable::find($duplicate->id))->toBeNull()
            ->and(EnvironmentVariable::find($first->id))->not->toBeNull();
    });

    test('still deletes a variable that the Compose file does not use', function () {
        $compose = "services:\n  web:\n    image: nginx\n";
        $service = Service::factory()->create([
            'server_id' => $this->server->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
            'environment_id' => $this->environment->id,
            'docker_compose_raw' => $compose,
            'docker_compose' => $compose,
        ]);
        $env = ($this->makeVariable)($service, 'PAR_C_UNUSED');

        $this->withHeaders($this->headers)
            ->deleteJson("/api/v1/services/{$service->uuid}/envs/{$env->uuid}")
            ->assertOk();

        expect(EnvironmentVariable::find($env->id))->toBeNull();
    });
});

describe('clearing a required environment variable through the API', function () {
    test('rejects an empty value on the single and bulk update', function (string $type, string $endpoint, bool $bulk) {
        $resource = ($this->makeResource)($type);
        $env = ($this->makeVariable)($resource, 'PAR_C_REQ', ['is_required' => true, 'value' => 'must-stay']);

        $payload = ['key' => 'PAR_C_REQ', 'value' => ''];
        if ($bulk) {
            $payload = ['data' => [$payload]];
        }

        $this->withHeaders($this->headers)
            ->patchJson("/api/v1/{$endpoint}/{$resource->uuid}/envs".($bulk ? '/bulk' : ''), $payload)
            ->assertStatus(422)
            ->assertJsonPath('errors.value.0', 'Required environment variables cannot be empty.');

        expect($env->fresh()->value)->toBe('must-stay');
    })->with([
        'application single' => ['application', 'applications', false],
        'application bulk' => ['application', 'applications', true],
        'service single' => ['service', 'services', false],
        'service bulk' => ['service', 'services', true],
        'database single' => ['database', 'databases', false],
        'database bulk' => ['database', 'databases', true],
    ]);

    test('still accepts a non-empty value for a required variable', function () {
        $application = ($this->makeResource)('application');
        $env = ($this->makeVariable)($application, 'PAR_C_REQ', ['is_required' => true, 'value' => 'old']);

        $this->withHeaders($this->headers)
            ->patchJson("/api/v1/applications/{$application->uuid}/envs", [
                'key' => 'PAR_C_REQ',
                'value' => 'new',
            ])
            ->assertStatus(201);

        expect($env->fresh()->value)->toBe('new');
    });
});

describe('built-in server variables through the API', function () {
    test('rejects a PATCH and a DELETE of both built-in keys', function (string $key, string $method) {
        $variable = SharedEnvironmentVariable::where('type', 'server')
            ->where('server_id', $this->server->id)
            ->where('key', $key)
            ->firstOrFail();
        $original = $variable->value;
        $url = "/api/v1/servers/{$this->server->uuid}/envs/{$variable->id}";

        $response = $method === 'PATCH'
            ? $this->withHeaders($this->headers)->patchJson($url, ['value' => 'par-c-changed'])
            : $this->withHeaders($this->headers)->deleteJson($url);

        $response->assertStatus(422);

        $fresh = SharedEnvironmentVariable::find($variable->id);
        expect($fresh)->not->toBeNull()
            ->and($fresh->value)->toBe($original);
    })->with([
        'uuid patch' => ['COOLIFY_SERVER_UUID', 'PATCH'],
        'uuid delete' => ['COOLIFY_SERVER_UUID', 'DELETE'],
        'name patch' => ['COOLIFY_SERVER_NAME', 'PATCH'],
        'name delete' => ['COOLIFY_SERVER_NAME', 'DELETE'],
    ]);

    test('still updates and deletes a custom server variable', function () {
        $variable = SharedEnvironmentVariable::create([
            'key' => 'PAR_C_SERVER_VAR',
            'value' => 'old',
            'type' => 'server',
            'server_id' => $this->server->id,
            'team_id' => $this->team->id,
        ]);
        $url = "/api/v1/servers/{$this->server->uuid}/envs/{$variable->id}";

        $this->withHeaders($this->headers)
            ->patchJson($url, ['value' => 'new'])
            ->assertOk();
        expect($variable->fresh()->value)->toBe('new');

        $this->withHeaders($this->headers)
            ->deleteJson($url)
            ->assertOk();
        expect(SharedEnvironmentVariable::find($variable->id))->toBeNull();
    });
});

describe('bulk environment variable update validation', function () {
    test('saves no item when a later item is invalid', function (string $type, string $endpoint) {
        $resource = ($this->makeResource)($type);
        $existing = ($this->makeVariable)($resource, 'PAR_C_KNOWN', ['value' => 'old']);

        $this->withHeaders($this->headers)
            ->patchJson("/api/v1/{$endpoint}/{$resource->uuid}/envs/bulk", [
                'data' => [
                    ['key' => 'PAR_C_KNOWN', 'value' => 'new'],
                    ['key' => 'PAR_C_NEW', 'value' => 'created'],
                    ['key' => 'BAD$(id)', 'value' => 'invalid'],
                ],
            ])
            ->assertStatus(422);

        expect($existing->fresh()->value)->toBe('old')
            ->and($resource->environment_variables()->where('key', 'PAR_C_NEW')->exists())->toBeFalse();
    })->with([
        'application' => ['application', 'applications'],
        'service' => ['service', 'services'],
        'database' => ['database', 'databases'],
    ]);

    test('still saves all items of a valid bulk update', function () {
        $application = ($this->makeResource)('application');
        $existing = ($this->makeVariable)($application, 'PAR_C_KNOWN', ['value' => 'old']);

        $this->withHeaders($this->headers)
            ->patchJson("/api/v1/applications/{$application->uuid}/envs/bulk", [
                'data' => [
                    ['key' => 'PAR_C_KNOWN', 'value' => 'new'],
                    ['key' => 'PAR_C_NEW', 'value' => 'created'],
                ],
            ])
            ->assertStatus(201);

        expect($existing->fresh()->value)->toBe('new')
            ->and($application->environment_variables()->where('key', 'PAR_C_NEW')->first()?->value)->toBe('created');
    });
});

test('DELETE finds only real references to a variable in the Compose file', function (string $key, string $value, int $status) {
    $compose = "services:\n  web:\n    image: nginx\n    environment:\n      TARGET: '{$value}'\n";
    $service = Service::factory()->create([
        'server_id' => $this->server->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'environment_id' => $this->environment->id,
        'docker_compose_raw' => $compose,
        'docker_compose' => $compose,
    ]);
    $env = ($this->makeVariable)($service, $key);

    $this->withHeaders($this->headers)
        ->deleteJson("/api/v1/services/{$service->uuid}/envs/{$env->uuid}")
        ->assertStatus($status);

    expect(EnvironmentVariable::whereKey($env->id)->exists())->toBe($status === 422);
})->with([
    'name is the start of another name' => ['DB', '$DB_HOST/x', 200],
    'escaped dollar sign' => ['DB', '$$DB', 200],
    'plain reference' => ['DB', '$DB/x', 422],
    'braces' => ['DB_URL', '${DB_URL}', 422],
    'braces with a default' => ['DB_URL', '${DB_URL:-x}', 422],
]);

test('a bulk update saves no item when the model refuses a later item', function (string $type, string $endpoint) {
    $resource = ($this->makeResource)($type);
    $existing = ($this->makeVariable)($resource, 'PAR_C_KNOWN', ['value' => 'old']);

    $response = $this->withHeaders($this->headers)
        ->patchJson("/api/v1/{$endpoint}/{$resource->uuid}/envs/bulk", ['data' => [
            ['key' => 'PAR_C_KNOWN', 'value' => 'new'],
            ['key' => 'PAR_C_NUL', 'value' => "a\0b"],
        ]]);

    $response->assertUnprocessable()->assertJsonValidationErrors('value');

    expect($existing->fresh()->value)->toBe('old');
})->with([
    'application' => ['application', 'applications'],
    'service' => ['service', 'services'],
    'database' => ['database', 'databases'],
]);

test('the API cannot create a server variable with a predefined name', function (bool $rename) {
    SharedEnvironmentVariable::where('server_id', $this->server->id)->delete();
    $url = "/api/v1/servers/{$this->server->uuid}/envs";
    $custom = SharedEnvironmentVariable::create(['key' => 'PAR_C_CUSTOM', 'value' => 'x', 'type' => 'server', 'server_id' => $this->server->id, 'team_id' => $this->team->id]);

    $response = $rename
        ? $this->withHeaders($this->headers)->patchJson("{$url}/{$custom->id}", ['key' => 'COOLIFY_SERVER_NAME'])
        : $this->withHeaders($this->headers)->postJson($url, ['key' => 'COOLIFY_SERVER_NAME', 'value' => 'x']);

    $response->assertStatus(422);
    expect(SharedEnvironmentVariable::where('server_id', $this->server->id)->pluck('key')->all())->toBe(['PAR_C_CUSTOM']);
})->with(['create' => [false], 'rename' => [true]]);

test('a bulk update retries a deadlock and returns only committed variables', function (string $type, string $endpoint) {
    $resource = ($this->makeResource)($type);
    // Laravel retries only the outer transaction. End the RefreshDatabase transaction first.
    DB::commit();
    $deadlocked = false;
    EnvironmentVariable::creating(function (EnvironmentVariable $variable) use (&$deadlocked) {
        if (! $deadlocked && $variable->key === 'PAR_C_SECOND') {
            $deadlocked = true;
            throw new PDOException('deadlock detected');
        }
    });

    $response = $this->withHeaders($this->headers)
        ->patchJson("/api/v1/{$endpoint}/{$resource->uuid}/envs/bulk", ['data' => [
            ['key' => 'PAR_C_FIRST', 'value' => 'one'],
            ['key' => 'PAR_C_SECOND', 'value' => 'two'],
        ]]);

    $response->assertCreated()->assertJsonCount(2);
    expect($deadlocked)->toBeTrue();
    foreach (['PAR_C_FIRST' => 'one', 'PAR_C_SECOND' => 'two'] as $key => $value) {
        $saved = $resource->environment_variables()->where('key', $key)->sole();
        expect($saved->value)->toBe($value);
        $response->assertJsonFragment(['key' => $key, 'uuid' => $saved->uuid]);
    }
})->with([
    'application' => ['application', 'applications'],
    'service' => ['service', 'services'],
    'database' => ['database', 'databases'],
]);
