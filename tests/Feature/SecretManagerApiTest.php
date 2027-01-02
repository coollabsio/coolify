<?php

use App\Exceptions\RemoteSecretException;
use App\Models\Application;
use App\Models\AuditEvent;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Str;

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->withoutDefer();
    config(['app.maintenance.driver' => 'file']);
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0, 'is_api_enabled' => true]));

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);
    $this->bearerToken = $this->user->createToken('secret-manager-api-test', ['*'])->plainTextToken;

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $this->environment = $environment;
    $this->destination = $destination;
    $this->application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
});

function secretManagerApiHeaders(string $token): array
{
    return ['Authorization' => 'Bearer '.$token];
}

test('a secret manager integration token can be created through the api', function () {
    Http::fake(['https://api.doppler.com/v3/me' => Http::response([], 200)]);

    $response = $this->withHeaders(secretManagerApiHeaders($this->bearerToken))
        ->postJson('/api/v1/security/integration-tokens', [
            'provider' => 'doppler',
            'name' => 'Production secrets',
            'token' => 'dp.st.secret',
        ])
        ->assertCreated()
        ->assertJsonStructure(['uuid']);

    $token = IntegrationToken::query()->whereUuid($response->json('uuid'))->firstOrFail();

    expect($token->team_id)->toBe($this->team->id)
        ->and($token->capabilities)->toBe(['secrets']);

    $this->assertDatabaseHas('audit_events', [
        'team_id' => $this->team->id,
        'event' => 'api.integration_token.created',
        'resource_uuid' => $token->uuid,
    ]);
});

test('secret manager provider base urls only accept http and https', function (string $provider, array $metadata) {
    Http::fake();

    $this->withHeaders(secretManagerApiHeaders($this->bearerToken))
        ->postJson('/api/v1/security/integration-tokens', [
            'provider' => $provider,
            'name' => 'Invalid base URL',
            'token' => 'token',
            'metadata' => $metadata,
        ])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('metadata.base_url');

    Http::assertNothingSent();
})->with([
    'infisical' => ['infisical', ['base_url' => 'ftp://infisical.example.com', 'client_id' => 'client-1']],
    'vault' => ['vault', ['base_url' => 'ftp://vault.example.com']],
]);

test('an application can be configured to use a secret manager through the api', function () {
    $token = IntegrationToken::query()->create([
        'team_id' => $this->team->id,
        'provider' => 'doppler',
        'name' => 'Production secrets',
        'token' => 'dp.sa.secret',
        'capabilities' => ['secrets'],
    ]);

    $this->withHeaders(secretManagerApiHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}/secret-manager", [
            'integration_token_uuid' => $token->uuid,
            'settings' => [
                'project' => 'website',
                'config' => 'production',
            ],
        ])
        ->assertOk()
        ->assertJsonPath('integration_token_uuid', $token->uuid)
        ->assertJsonPath('provider', 'doppler')
        ->assertJsonPath('settings.project', 'website');

    $link = $this->application->secretManagerLink()->firstOrFail();

    expect($link->integration_token_id)->toBe($token->id)
        ->and($link->settings)->toBe(['project' => 'website', 'config' => 'production']);

    $this->assertDatabaseHas('audit_events', [
        'team_id' => $this->team->id,
        'event' => 'api.application.secret_manager.source_updated',
        'resource_uuid' => $this->application->uuid,
    ]);
});

function secretManagerApiDopplerToken(object $test): IntegrationToken
{
    return IntegrationToken::query()->create([
        'team_id' => $test->team->id, 'provider' => 'doppler', 'name' => 'Doppler', 'token' => 'dp.st.secret-value', 'capabilities' => ['secrets'],
    ]);
}

function secretManagerApiResource(object $test, string $type): Application|Service|StandalonePostgresql
{
    return match ($type) {
        'applications' => $test->application,
        'services' => Service::factory()->create([
            'server_id' => $test->destination->server_id,
            'destination_id' => $test->destination->id,
            'destination_type' => $test->destination->getMorphClass(),
            'environment_id' => $test->environment->id,
        ]),
        'databases' => StandalonePostgresql::create([
            'uuid' => (string) Str::uuid(), 'name' => 'db', 'postgres_user' => 'postgres', 'postgres_password' => 'pg-secret',
            'postgres_db' => 'app', 'image' => 'postgres:17', 'environment_id' => $test->environment->id,
            'destination_id' => $test->destination->id, 'destination_type' => $test->destination->getMorphClass(),
        ]),
    };
}

test('a secret manager source is linked, read, and removed for each resource type', function (string $type) {
    $token = secretManagerApiDopplerToken($this);
    $resource = secretManagerApiResource($this, $type);
    $headers = secretManagerApiHeaders($this->bearerToken);

    $update = $this->withHeaders($headers)->patchJson("/api/v1/{$type}/{$resource->uuid}/secret-manager", ['integration_token_uuid' => $token->uuid])->assertOk();
    expect($update->getContent())->not->toContain('secret-value');
    $read = $this->withHeaders($headers)->getJson("/api/v1/{$type}/{$resource->uuid}/secret-manager")
        ->assertOk()
        ->assertJson(['linked' => true, 'integration_token_uuid' => $token->uuid, 'provider' => 'doppler', 'available_tokens' => [['uuid' => $token->uuid]]]);
    expect($read->getContent())->not->toContain('secret-value');

    $this->withHeaders($headers)->deleteJson("/api/v1/{$type}/{$resource->uuid}/secret-manager")->assertOk();
    expect($resource->secretManagerLink()->exists())->toBeFalse();
})->with(['applications', 'services', 'databases']);

test('remote key names are listed and imported as references, and values are never returned', function () {
    $token = secretManagerApiDopplerToken($this);
    $this->application->secretManagerLink()->create(['integration_token_id' => $token->id]);
    $this->application->environment_variables()->create(['key' => 'EXISTING', 'value' => 'x']);
    Http::fake(['https://api.doppler.com/v3/configs/config/secrets/download*' => Http::response([
        'API_KEY' => 'remote-value-1', 'EXISTING' => 'remote-value-2', 'db-password' => 'remote-value-3',
    ])]);
    $headers = secretManagerApiHeaders($this->bearerToken);
    $base = "/api/v1/applications/{$this->application->uuid}/secret-manager";

    $keys = $this->withHeaders($headers)->getJson("{$base}/keys")->assertOk()->assertExactJson(['keys' => ['API_KEY', 'EXISTING', 'db-password']]);
    $import = $this->withHeaders($headers)->postJson("{$base}/import")->assertOk()->assertExactJson(['imported' => ['API_KEY'], 'skipped' => ['db-password']]);

    expect($keys->getContent())->not->toContain('remote-value')->not->toContain('secret-value')
        ->and($import->getContent())->not->toContain('remote-value')->not->toContain('secret-value')
        ->and($this->application->environment_variables()->where('key', 'API_KEY')->value('value'))->toBe('{{vault.API_KEY}}');
});

test('a failing secret manager returns 400 without the token secret', function (string $method, string $path) {
    $token = secretManagerApiDopplerToken($this);
    $this->application->secretManagerLink()->create(['integration_token_id' => $token->id]);
    Http::fake(['https://api.doppler.com/*' => Http::response(['messages' => ['Internal error']], 500)]);

    $response = $this->withHeaders(secretManagerApiHeaders($this->bearerToken))
        ->json($method, "/api/v1/applications/{$this->application->uuid}/secret-manager/{$path}", ['key' => 'API_KEY'])
        ->assertStatus(400);

    expect($response->getContent())->not->toContain('secret-value');
})->with([
    'keys' => ['GET', 'keys'],
    'references' => ['POST', 'references'],
    'import' => ['POST', 'import'],
]);

test('a reference is added only for a remote key with a valid name that has no variable yet', function (string $key, ?string $error) {
    $token = secretManagerApiDopplerToken($this);
    $this->application->secretManagerLink()->create(['integration_token_id' => $token->id]);
    $this->application->environment_variables()->create(['key' => 'EXISTING', 'value' => 'x']);
    Http::fake(['https://api.doppler.com/*' => Http::response(['API_KEY' => 'v', 'EXISTING' => 'v', 'db-password' => 'v'])]);

    $response = $this->withHeaders(secretManagerApiHeaders($this->bearerToken))
        ->postJson("/api/v1/applications/{$this->application->uuid}/secret-manager/references", ['key' => $key]);

    if ($error === null) {
        $response->assertCreated();
        expect($this->application->environment_variables()->where('key', $key)->value('value'))->toBe("{{vault.{$key}}}");
    } else {
        $response->assertUnprocessable()->assertJsonPath('errors.key.0', $error);
    }
})->with([
    'remote key' => ['API_KEY', null],
    'unknown key' => ['MISSING', 'MISSING is not a key of the secret manager source.'],
    'invalid name' => ['db-password', 'db-password is not a valid variable name.'],
    'existing variable' => ['EXISTING', 'A variable with the key EXISTING already exists.'],
]);

test('a member with read access can read the source but not list keys or remove it', function () {
    $member = User::factory()->create();
    $this->team->members()->attach($member, ['role' => 'member']);
    Http::fake();
    $base = "/api/v1/applications/{$this->application->uuid}/secret-manager";

    $readOnly = $member->createToken('member-read', ['read'])->plainTextToken;
    $this->withHeaders(secretManagerApiHeaders($readOnly))->getJson($base)->assertOk();
    $this->withHeaders(secretManagerApiHeaders($readOnly))->getJson("{$base}/keys")->assertForbidden();
    $this->withHeaders(secretManagerApiHeaders($readOnly))->deleteJson($base)->assertForbidden();
    Http::assertNothingSent();
});

test('a member with read access sees the provider but not the tokens and settings of the source', function () {
    $token = secretManagerApiDopplerToken($this);
    $settings = ['project' => 'web', 'config' => 'prd'];
    $this->application->secretManagerLinks()->create(['name' => 'default', 'integration_token_id' => $token->id, 'settings' => $settings]);
    $member = User::factory()->create();
    $this->team->members()->attach($member, ['role' => 'member']);
    $base = "/api/v1/applications/{$this->application->uuid}/secret-manager";

    $response = $this->withHeaders(secretManagerApiHeaders($member->createToken('member-read', ['read'])->plainTextToken))
        ->getJson($base)
        ->assertOk()
        ->assertJson([
            'linked' => true,
            'provider' => 'doppler',
            'integration_token_uuid' => null,
            'settings' => null,
            'available_tokens' => [],
            'sources' => [['name' => 'default', 'provider' => 'doppler', 'integration_token_uuid' => null, 'settings' => null]],
        ]);
    expect($response->json('available_tokens'))->toBe([])
        ->and($response->getContent())->not->toContain($token->uuid);

    app('auth')->forgetGuards();
    $this->withHeaders(secretManagerApiHeaders($this->user->createToken('owner-read', ['read'])->plainTextToken))
        ->getJson($base)
        ->assertOk()
        ->assertJsonPath('integration_token_uuid', $token->uuid)
        ->assertJsonPath('settings', $settings)
        ->assertJsonPath('available_tokens.0.uuid', $token->uuid);
});

test('a token or resource of another team cannot be used', function () {
    $otherTeam = Team::factory()->create();
    $foreignToken = IntegrationToken::query()->create([
        'team_id' => $otherTeam->id, 'provider' => 'doppler', 'name' => 'Foreign', 'token' => 'dp.st.x', 'capabilities' => ['secrets'],
    ]);
    $otherTeam->members()->attach($this->user, ['role' => 'owner']);
    $otherBearer = $this->user->createToken('other', ['*'], teamId: $otherTeam->id)->plainTextToken;

    $this->withHeaders(secretManagerApiHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}/secret-manager", ['integration_token_uuid' => $foreignToken->uuid])
        ->assertNotFound();
    app('auth')->forgetGuards();
    $this->withHeaders(secretManagerApiHeaders($otherBearer))
        ->getJson("/api/v1/applications/{$this->application->uuid}/secret-manager")
        ->assertNotFound();

    expect($this->application->secretManagerLink()->exists())->toBeFalse();
});

test('named sources are linked, listed, referenced, and removed through the api', function () {
    $token = secretManagerApiDopplerToken($this);
    $headers = secretManagerApiHeaders($this->bearerToken);
    $base = "/api/v1/applications/{$this->application->uuid}/secret-manager";
    Http::fake(['https://api.doppler.com/*' => Http::response(['API_URL' => 'remote-url-value'])]);

    $this->withHeaders($headers)->patchJson($base, ['integration_token_uuid' => $token->uuid])->assertOk()->assertJsonPath('name', 'default');
    $this->withHeaders($headers)->patchJson($base, ['name' => 'urls', 'integration_token_uuid' => $token->uuid])->assertOk()->assertJsonPath('name', 'urls');

    $read = $this->withHeaders($headers)->getJson("{$base}?name=urls")
        ->assertOk()
        ->assertJson(['name' => 'urls', 'linked' => true, 'integration_token_uuid' => $token->uuid])
        ->assertJsonPath('sources.*.name', ['default', 'urls']);
    expect($read->getContent())->not->toContain('secret-value');
    $this->withHeaders($headers)->getJson("{$base}?name=other")->assertOk()->assertJson(['name' => 'other', 'linked' => false]);

    $this->withHeaders($headers)->postJson("{$base}/references", ['name' => 'urls', 'key' => 'API_URL'])
        ->assertCreated()
        ->assertExactJson(['key' => 'API_URL', 'value' => '{{vault.urls.API_URL}}']);
    expect($this->application->environment_variables()->where('key', 'API_URL')->value('value'))->toBe('{{vault.urls.API_URL}}');

    $this->withHeaders($headers)->getJson("{$base}/keys?name=other")->assertNotFound();
    $this->withHeaders($headers)->deleteJson("{$base}?name=urls")->assertOk();
    expect($this->application->secretManagerLinks()->pluck('name')->all())->toBe(['default']);
});

test('an invalid source name is rejected', function (string $method, string $path, array $body) {
    $this->withHeaders(secretManagerApiHeaders($this->bearerToken))
        ->json($method, "/api/v1/applications/{$this->application->uuid}/secret-manager{$path}", $body)
        ->assertUnprocessable()
        ->assertJsonValidationErrors('name');
})->with([
    'get' => ['GET', '?name=Bad.Name', []],
    'patch' => ['PATCH', '', ['name' => '-bad', 'integration_token_uuid' => 'x']],
]);

test('a named source of a resource of another team cannot be read or changed', function () {
    $token = secretManagerApiDopplerToken($this);
    $this->application->secretManagerLinks()->create(['name' => 'urls', 'integration_token_id' => $token->id]);
    $otherTeam = Team::factory()->create();
    $otherTeam->members()->attach($this->user, ['role' => 'owner']);
    $otherBearer = $this->user->createToken('other', ['*'], teamId: $otherTeam->id)->plainTextToken;
    $base = "/api/v1/applications/{$this->application->uuid}/secret-manager";

    $this->withHeaders(secretManagerApiHeaders($otherBearer))->getJson("{$base}?name=urls")->assertNotFound();
    $this->withHeaders(secretManagerApiHeaders($otherBearer))->deleteJson("{$base}?name=urls")->assertNotFound();

    expect($this->application->secretManagerLinkNamed('urls')->exists())->toBeTrue();
});

test('a read-only member cannot change a named source', function () {
    $token = secretManagerApiDopplerToken($this);
    $member = User::factory()->create();
    $this->team->members()->attach($member, ['role' => 'member']);
    $readOnly = $member->createToken('member-read', ['read'])->plainTextToken;

    $this->withHeaders(secretManagerApiHeaders($readOnly))
        ->patchJson("/api/v1/applications/{$this->application->uuid}/secret-manager", ['name' => 'urls', 'integration_token_uuid' => $token->uuid])
        ->assertForbidden();

    expect($this->application->secretManagerLinks()->exists())->toBeFalse();
});

test('environment restrictions apply to discovery, explicit links and previously linked sources', function () {
    Http::fake(['https://api.doppler.com/v3/me' => Http::response([], 200)]);
    $this->withHeaders(secretManagerApiHeaders($this->bearerToken));
    $tokens = '/api/v1/security/integration-tokens';
    $source = "/api/v1/applications/{$this->application->uuid}/secret-manager";
    $sandbox = Environment::factory()->create(['project_id' => $this->environment->project_id]);
    $uuid = $this->postJson($tokens, [
        'name' => 'Production', 'provider' => 'doppler', 'token' => 'dp.st.test',
        'environment_uuids' => [$sandbox->uuid],
    ])->assertCreated()->json('uuid');

    $this->getJson($source)->assertOk()->assertJsonCount(0, 'available_tokens');
    $this->patchJson($source, ['integration_token_uuid' => $uuid])->assertNotFound();
    $this->patchJson("$tokens/$uuid", ['environment_uuids' => [$this->environment->uuid]])->assertOk();
    $this->patchJson($source, ['integration_token_uuid' => $uuid])->assertOk();
    $link = $this->application->secretManagerLink()->with('integrationToken')->firstOrFail();
    $this->patchJson("$tokens/$uuid", ['environment_uuids' => []])->assertOk();
    $this->patchJson("$tokens/$uuid", ['name' => 'Revoked'])->assertOk();
    $this->getJson("$tokens/$uuid")->assertJsonPath('environment_uuids', []);
    expect(fn () => $link->fetchSecrets())->toThrow(RemoteSecretException::class);
    Http::assertSentCount(1);
    $this->patchJson("$tokens/$uuid", ['environment_uuids' => null])->assertOk();
    $this->getJson($source)->assertOk()->assertJsonCount(1, 'available_tokens');
});

test('invalid grants cannot change an allowlist and deleting the last environment denies access', function () {
    $allowed = Environment::factory()->create(['project_id' => $this->environment->project_id]);
    $other = Project::factory()->create(['team_id' => Team::factory()->create()->id]);
    $foreign = Environment::factory()->create(['project_id' => $other->id]);
    $token = IntegrationToken::factory()->create(['team_id' => $this->team->id, 'provider' => 'doppler', 'capabilities' => ['secrets']]);
    $token->syncEnvironmentAccess([$allowed->uuid]);
    $this->withHeaders(secretManagerApiHeaders($this->bearerToken));
    $path = "/api/v1/security/integration-tokens/{$token->uuid}";
    foreach ([[$foreign->uuid], [$allowed->uuid, $allowed->uuid], ['unknown']] as $invalid) {
        $this->patchJson($path, ['environment_uuids' => $invalid])->assertUnprocessable();
    }
    $this->getJson($path)->assertJsonPath('environment_uuids', [$allowed->uuid]);
    $allowed->delete();
    $this->getJson($path)->assertJsonPath('environment_uuids', []);
    $this->getJson("/api/v1/applications/{$this->application->uuid}/secret-manager")->assertJsonCount(0, 'available_tokens');
});

test('a cached value is unavailable after its environment grant is revoked', function () {
    Http::fake(['https://api.doppler.com/*' => Http::response(['DEMO' => 'value'])]);
    $token = IntegrationToken::factory()->create(['team_id' => $this->team->id, 'provider' => 'doppler', 'capabilities' => ['secrets']]);
    $token->syncEnvironmentAccess([$this->environment->uuid]);
    $this->application->secretManagerLink()->create(['integration_token_id' => $token->id]);
    $variable = $this->application->environment_variables()->create(['key' => 'DEMO', 'value' => '{{vault.DEMO}}']);
    expect($this->application->resolveSecretManagerEnvironmentVariable($variable))->toBe('value');
    $token->syncEnvironmentAccess([]);
    expect(fn () => $this->application->resolveSecretManagerEnvironmentVariable($variable))->toThrow(RemoteSecretException::class);
    Http::assertSentCount(1);
});

test('the api does not move a resource to an environment that its secret manager token does not allow', function (string $type) {
    $target = Environment::factory()->create(['project_id' => $this->environment->project_id]);
    $token = secretManagerApiDopplerToken($this);
    $token->syncEnvironmentAccess([$this->environment->uuid]);
    $resource = secretManagerApiResource($this, $type);
    $resource->secretManagerLinks()->create(['name' => 'urls', 'integration_token_id' => $token->id]);
    $this->withHeaders(secretManagerApiHeaders($this->bearerToken));
    $path = "/api/v1/{$type}/{$resource->uuid}/move";

    $error = $this->postJson($path, ['environment_uuid' => $target->uuid])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('environment_uuid')
        ->json('errors.environment_uuid.0');
    expect($error)->toContain('urls')
        ->and($resource->fresh()->environment_id)->toBe($this->environment->id);

    $token->syncEnvironmentAccess([$this->environment->uuid, $target->uuid]);
    $this->postJson($path, ['environment_uuid' => $target->uuid])->assertOk();
    expect($resource->fresh()->environment_id)->toBe($target->id);
})->with(['applications', 'services', 'databases']);

test('the api shows a source without access as unavailable and hides its details', function () {
    $token = secretManagerApiDopplerToken($this);
    $this->application->secretManagerLink()->create(['integration_token_id' => $token->id, 'settings' => ['project' => 'website']]);
    $this->withHeaders(secretManagerApiHeaders($this->bearerToken));
    $path = "/api/v1/applications/{$this->application->uuid}/secret-manager";

    $this->getJson($path)->assertOk()->assertJson([
        'linked' => true, 'available' => true, 'integration_token_uuid' => $token->uuid, 'provider' => 'doppler', 'settings' => ['project' => 'website'],
        'sources' => [['name' => 'default', 'available' => true, 'integration_token_uuid' => $token->uuid]],
    ]);

    $token->syncEnvironmentAccess([]);
    $hidden = ['available' => false, 'integration_token_uuid' => null, 'provider' => null, 'settings' => null];
    $this->getJson($path)->assertOk()->assertExactJson([
        'name' => 'default', 'linked' => true, ...$hidden, 'available_tokens' => [], 'sources' => [['name' => 'default', ...$hidden]],
    ]);
});

test('the audit log records the environment access of a token', function () {
    Http::fake(['https://api.doppler.com/v3/me' => Http::response([], 200)]);
    $this->withHeaders(secretManagerApiHeaders($this->bearerToken));
    $tokens = '/api/v1/security/integration-tokens';
    $uuid = $this->postJson($tokens, [
        'name' => 'Production', 'provider' => 'doppler', 'token' => 'dp.st.test', 'environment_uuids' => [$this->environment->uuid],
    ])->assertCreated()->json('uuid');
    $this->patchJson("$tokens/$uuid", ['environment_uuids' => null])->assertOk();
    $this->patchJson("$tokens/$uuid", ['name' => 'Renamed'])->assertOk();

    $events = AuditEvent::query()->where('resource_uuid', $uuid)->orderBy('id')->get();
    expect($events->pluck('event')->all())->toBe(['api.integration_token.created', 'api.integration_token.updated', 'api.integration_token.updated'])
        ->and($events[0]->metadata['environment_uuids'])->toBe([$this->environment->uuid])
        ->and($events[1]->metadata['previous_environment_uuids'])->toBe([$this->environment->uuid])
        ->and($events[1]->metadata['environment_uuids'])->toBe('all')
        ->and($events[2]->metadata)->not->toHaveKey('environment_uuids');
});
