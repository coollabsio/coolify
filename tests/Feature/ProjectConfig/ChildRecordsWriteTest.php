<?php

use App\Jobs\ServerStorageSaveJob;
use App\Models\Application;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentVariable;
use App\Models\IntegrationToken;
use App\Models\Server;
use App\Models\Tag;
use App\Services\ProjectConfig\AdapterRegistry;
use App\Services\ProjectConfig\ApplyContext;
use App\Services\ProjectConfig\ManagedResources;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

beforeEach(function () {
    Queue::fake([ServerStorageSaveJob::class]);
    $this->fx = projectConfigFixture();
    $link = EnvironmentConfigLink::factory()->create(['environment_id' => $this->fx['environment']->id]);
    $this->ctx = ApplyContext::for($link->fresh());
    $this->adapter = app(AdapterRegistry::class)->for('application');
    $this->application = ManagedResources::whileApplying(fn () => $this->adapter->create('api', childWriteDesired(), $this->ctx));
});

function childWriteDesired(array $extra = []): array
{
    return array_merge([
        'type' => 'application',
        'server' => 'prod-1',
        'source' => ['repository' => 'https://github.com/acme/api', 'branch' => 'main'],
        'build' => ['pack' => 'dockerfile'],
        'ports' => ['exposes' => '3000'],
    ], $extra);
}

function childWrite(array $extra): Application
{
    $app = test()->application->fresh();
    ManagedResources::whileApplying(fn () => test()->adapter->update($app, childWriteDesired($extra), test()->ctx));

    return $app->fresh();
}

function childWriteValue(Application $app, string $key, bool $preview = false): ?string
{
    return EnvironmentVariable::where('resourceable_type', $app->getMorphClass())->where('resourceable_id', $app->id)
        ->where('key', $key)->where('is_preview', $preview)->first()?->value;
}

it('writes plain values and keeps one production and one preview row', function () {
    $app = childWrite(['env' => ['NODE_ENV' => ['value' => 'production']]]);
    childWrite(['env' => ['NODE_ENV' => ['value' => 'production']]]);

    expect(childWriteValue($app, 'NODE_ENV'))->toBe('production')
        ->and(childWriteValue($app, 'NODE_ENV', true))->toBe('production')
        ->and(EnvironmentVariable::where('resourceable_id', $app->id)->where('key', 'NODE_ENV')->count())->toBe(2);
});

it('never changes a required value that was set in Coolify', function () {
    $app = childWrite(['env' => ['STRIPE_KEY' => ['required' => true]]]);
    EnvironmentVariable::where('resourceable_id', $app->id)->where('key', 'STRIPE_KEY')->where('is_preview', false)->first()->update(['value' => 'sk_live']);

    $app = childWrite(['env' => ['STRIPE_KEY' => ['required' => true]]]);

    expect(childWriteValue($app, 'STRIPE_KEY'))->toBe('sk_live');
});

it('keeps a generated value and replaces it when the rotation grows', function () {
    $app = childWrite(['env' => ['SESSION' => ['generate' => 'password', 'length' => 32]]]);
    $first = childWriteValue($app, 'SESSION');
    childWrite(['env' => ['SESSION' => ['generate' => 'password', 'length' => 32]]]);
    $kept = childWriteValue($app, 'SESSION');
    childWrite(['env' => ['SESSION' => ['generate' => 'password', 'length' => 32, 'rotation' => 1]]]);

    expect(strlen($first))->toBe(32)
        ->and($kept)->toBe($first)
        ->and(childWriteValue($app, 'SESSION'))->not->toBe($first)
        ->and(childWriteValue($app, 'SESSION', true))->toBe(childWriteValue($app, 'SESSION'));
});

it('generates uuid and base64 values', function () {
    $app = childWrite(['env' => ['ID' => ['generate' => 'uuid'], 'KEY' => ['generate' => 'base64']]]);

    expect(childWriteValue($app, 'ID'))->toMatch('/^[0-9a-f-]{36}$/')
        ->and(strlen(childWriteValue($app, 'KEY')))->toBe(32);
});

it('stores shared, vault, and resource references', function () {
    $this->ctx->resolvedRefs['resource.db.internal_url'] = 'postgres://db:5432/app';
    $app = childWrite(['env' => [
        'SENDGRID' => ['ref' => 'team.SENDGRID_KEY'],
        'API_KEY' => ['ref' => 'vault.API_KEY'],
        'DATABASE_URL' => ['ref' => 'resource.db.internal_url'],
    ]]);

    expect(childWriteValue($app, 'SENDGRID'))->toBe('{{team.SENDGRID_KEY}}')
        ->and(childWriteValue($app, 'API_KEY'))->toBe('{{vault.API_KEY}}')
        ->and(childWriteValue($app, 'DATABASE_URL'))->toBe('postgres://db:5432/app');
});

it('removes variables that leave the file, also their preview rows', function () {
    $app = childWrite(['env' => ['A' => ['value' => '1'], 'B' => ['value' => '2']]]);
    $app = childWrite(['env' => ['A' => ['value' => '1']]]);

    expect(EnvironmentVariable::where('resourceable_id', $app->id)->where('key', 'B')->count())->toBe(0);
});

it('writes an explicit preview value', function () {
    $app = childWrite(['env' => ['API_URL' => ['value' => 'https://api.acme.com', 'preview' => ['value' => 'https://pr.acme.com']]]]);

    expect(childWriteValue($app, 'API_URL'))->toBe('https://api.acme.com')
        ->and(childWriteValue($app, 'API_URL', true))->toBe('https://pr.acme.com');
});

it('marks a preview row that copies the production value', function () {
    $previewRow = fn (Application $app, string $key) => EnvironmentVariable::where('resourceable_id', $app->id)->where('key', $key)->where('is_preview', true)->first();
    childWrite(['env' => ['NODE_ENV' => ['value' => 'production']]]);
    $app = childWrite([
        'env' => ['NODE_ENV' => ['value' => 'staging'], 'API_URL' => ['value' => 'https://api.acme.com', 'preview' => ['value' => 'https://pr.acme.com']]],
    ]);

    expect($previewRow($app, 'NODE_ENV')->value)->toBe('staging')
        ->and($previewRow($app, 'NODE_ENV')->is_production_value_copy)->toBeTrue()
        ->and($previewRow($app, 'API_URL')->is_production_value_copy)->toBeFalse();
});

it('reads back what it wrote for every child group', function () {
    $other = Server::factory()->create(['team_id' => $this->fx['team']->id, 'name' => 'prod-2']);
    $token = IntegrationToken::factory()->create(['team_id' => $this->fx['team']->id, 'provider' => 'doppler', 'name' => 'doppler-prod', 'capabilities' => ['secrets']]);
    $desired = childWriteDesired([
        'env' => ['NODE_ENV' => ['value' => 'production', 'buildtime' => false], 'TOKEN' => ['required' => true]],
        'storages' => ['data' => ['mount' => '/data'], 'logs' => ['mount' => '/logs', 'host_path' => '/var/log/api']],
        'files' => ['/etc/app.conf' => ['content' => "a=1\n"], '/cache' => ['is_directory' => true]],
        'scheduled_tasks' => ['cleanup' => ['command' => 'php artisan cleanup', 'frequency' => 'daily', 'timeout' => 600]],
        'tags' => ['web', 'api'],
        'secret_manager' => ['token' => 'doppler-prod', 'settings' => ['project' => 'api', 'config' => 'prd']],
        'additional_servers' => [['server' => 'prod-2']],
    ]);
    $app = childWrite(array_diff_key($desired, childWriteDesired()));

    expect($this->adapter->read($app, $this->ctx))->toEqual($this->adapter->canonical('api', $desired))
        ->and($app->persistentStorages()->pluck('name')->all())->toContain($app->uuid.'-data');

    $app = childWrite([]);
    expect($this->adapter->read($app, $this->ctx))->not->toHaveKeys(['env', 'storages', 'files', 'scheduled_tasks', 'tags', 'secret_manager', 'additional_servers']);
});

it('limits a variable to the containers that the file lists, also its preview', function () {
    $app = childWrite(['env' => ['QUEUE' => ['value' => 'redis', 'containers' => ['worker', 'app', 'worker']]]]);
    $rows = EnvironmentVariable::where('resourceable_id', $app->id)->where('key', 'QUEUE')->get();

    expect($rows)->toHaveCount(2)
        ->and($rows->pluck('compose_services')->unique()->values()->all())->toBe([['worker', 'app']])
        ->and($this->adapter->read($app, $this->ctx)['env']['QUEUE'])->toBe(['containers' => ['app', 'worker'], 'value' => 'redis']);

    $app = childWrite(['env' => ['QUEUE' => ['value' => 'redis']]]);

    expect(EnvironmentVariable::where('resourceable_id', $app->id)->where('key', 'QUEUE')->pluck('compose_services')->unique()->all())->toBe([null]);
});

it('does not use tags of another team', function () {
    $other = projectConfigFixture();
    $foreign = Tag::create(['name' => 'web', 'team_id' => $other['team']->id]);

    $app = childWrite(['tags' => ['web']]);

    expect($app->tags()->first()->id)->not->toBe($foreign->id)
        ->and($app->tags()->first()->team_id)->toBe($this->fx['team']->id);
});

it('fails validation for unknown child references before any write', function () {
    $other = projectConfigFixture();
    IntegrationToken::factory()->create(['team_id' => $other['team']->id, 'provider' => 'doppler', 'name' => 'foreign', 'capabilities' => ['secrets']]);
    $errors = $this->adapter->validate('api', childWriteDesired([
        'secret_manager' => ['token' => 'foreign'],
        'additional_servers' => [['server' => 'nope']],
        'files' => ['../etc/passwd' => ['content' => 'x']],
    ]), $this->ctx);

    expect(array_map(fn ($e) => $e->path, $errors))->toContain(
        'resources.api.secret_manager.token',
        'resources.api.additional_servers.0.server',
        'resources.api.files.../etc/passwd',
    );
});

function childPreviewRow(Application $app, string $key): ?EnvironmentVariable
{
    return EnvironmentVariable::where('resourceable_id', $app->id)->where('resourceable_type', $app->getMorphClass())
        ->where('key', $key)->where('is_preview', true)->first();
}

/** A variable set in Coolify before the file managed it: production and preview have different values. */
function childAdoptedVariable(Application $app, string $key, string $production, string $preview): void
{
    ManagedResources::whileApplying(function () use ($app, $key, $production, $preview) {
        EnvironmentVariable::create(['key' => $key, 'value' => $production, 'resourceable_type' => $app->getMorphClass(), 'resourceable_id' => $app->id]);
        childPreviewRow($app, $key)->update(['value' => $preview]);
    });
}

it('keeps a different preview value of a required variable through export and apply', function () {
    $app = $this->application->fresh();
    childAdoptedVariable($app, 'DB_URL', 'postgres://prod', 'postgres://pr');
    $exported = $this->adapter->read($app, $this->ctx)['env'];
    expect($exported['DB_URL'])->toBe(['required' => true]);

    $app = childWrite(['env' => $exported]);
    $app = childWrite(['env' => $exported + ['NEW' => ['value' => '1']]]);

    expect(childWriteValue($app, 'DB_URL'))->toBe('postgres://prod')
        ->and(childWriteValue($app, 'DB_URL', true))->toBe('postgres://pr')
        ->and($this->adapter->read($app, $this->ctx)['env'])->toBe($this->adapter->canonical('api', childWriteDesired(['env' => $exported + ['NEW' => ['value' => '1']]]))['env']);
});

it('keeps preview-only variables that the file cannot express', function () {
    $app = $this->application->fresh();
    ManagedResources::whileApplying(fn () => EnvironmentVariable::create(['key' => 'PR_ONLY', 'value' => 'pr', 'is_preview' => true, 'resourceable_type' => $app->getMorphClass(), 'resourceable_id' => $app->id]));

    $app = childWrite(['env' => ['A' => ['value' => '1']]]);

    expect(childWriteValue($app, 'PR_ONLY', true))->toBe('pr');
});

it('keeps an adopted preview value when the file adds the variable, and shows it in the plan', function () {
    $app = $this->application->fresh();
    ManagedResources::whileApplying(fn () => EnvironmentVariable::create(['key' => 'API_URL', 'value' => 'https://pr.acme.com', 'is_preview' => true, 'resourceable_type' => $app->getMorphClass(), 'resourceable_id' => $app->id]));

    $app = childWrite(['env' => ['API_URL' => ['value' => 'https://api.acme.com']]]);

    expect(childWriteValue($app, 'API_URL', true))->toBe('https://pr.acme.com')
        ->and($this->adapter->read($app, $this->ctx)['env']['API_URL'])->toEqual(['value' => 'https://api.acme.com', 'preview' => ['required' => true]]);
});

it('keeps an empty preview value of an exported variable through repeated applies', function () {
    $app = $this->application->fresh();
    childAdoptedVariable($app, 'BENCH_THEME', 'production-theme', '');
    $exported = $this->adapter->read($app, $this->ctx)['env'];

    childWrite(['env' => $exported]);
    $app = childWrite(['env' => $exported, 'description' => 'Changed']);

    expect($app->description)->toBe('Changed')
        ->and(childWriteValue($app, 'BENCH_THEME'))->toBe('production-theme')
        ->and(childWriteValue($app, 'BENCH_THEME', true))->toBe('')
        ->and(childPreviewRow($app, 'BENCH_THEME')->is_production_value_copy)->toBeFalse()
        ->and($this->adapter->read($app, $this->ctx)['env'])->toBe($exported);
});

it('keeps the own preview value when the file starts to set the production value, and shows it in the plan', function (string $preview, bool $appliedBefore, array $entry) {
    $this->ctx->resolvedRefs['resource.db.internal_url'] = 'postgres://prod-2';
    $app = $this->application->fresh();
    childAdoptedVariable($app, 'DB_URL', 'postgres://prod', $preview);
    if ($appliedBefore) {
        childWrite(['env' => ['DB_URL' => ['required' => true]]]);
    }

    childWrite(['env' => ['DB_URL' => $entry]]);
    $app = childWrite(['env' => ['DB_URL' => $entry]]);

    expect(childWriteValue($app, 'DB_URL'))->toBe('postgres://prod-2')
        ->and(childWriteValue($app, 'DB_URL', true))->toBe($preview)
        ->and($this->adapter->read($app, $this->ctx)['env']['DB_URL'])->toEqual($entry + ['preview' => ['required' => true]]);
})->with([
    'empty' => [''],
    'different' => ['postgres://pr'],
])->with([
    'first apply' => [false],
    'after an apply' => [true],
])->with([
    'value' => [['value' => 'postgres://prod-2']],
    'reference' => [['ref' => 'resource.db.internal_url']],
]);

it('keeps empty previews when the file turns on production values in previews, and shows them in the plan', function () {
    $env = ['TOKEN' => ['value' => 'secret']];
    childWrite(['settings' => ['use_production_values_in_previews' => false], 'env' => $env]);
    $app = childWrite(['env' => $env]);

    expect(childWriteValue($app, 'TOKEN', true))->toBe('')
        ->and($this->adapter->read($app, $this->ctx)['env']['TOKEN'])->toEqual(['value' => 'secret', 'preview' => ['required' => true]]);
});

it('fills the preview when an empty production variable gets its first value from the file', function () {
    childWrite(['env' => ['TOKEN' => ['required' => true]]]);
    $app = childWrite(['env' => ['TOKEN' => ['value' => 'secret']]]);

    expect(childWriteValue($app, 'TOKEN', true))->toBe('secret')
        ->and($this->adapter->read($app, $this->ctx)['env'])->toBe(['TOKEN' => ['value' => 'secret']]);
});

it('follows production again when the file removes the preview value', function () {
    childWrite(['env' => ['API_URL' => ['value' => 'https://api.acme.com', 'preview' => ['value' => 'https://pr.acme.com']]]]);
    $app = childWrite(['env' => ['API_URL' => ['value' => 'https://api.acme.com']]]);

    expect(childWriteValue($app, 'API_URL', true))->toBe('https://api.acme.com')
        ->and($this->adapter->read($app, $this->ctx)['env'])->toBe(['API_URL' => ['value' => 'https://api.acme.com']]);
});

it('copies required production when the file removes an explicit empty preview', function () {
    childWrite(['env' => ['TOKEN' => ['value' => 'production-token']]]);
    $app = childWrite(['env' => ['TOKEN' => ['required' => true, 'preview' => ['value' => '']]]]);
    expect(childWriteValue($app, 'TOKEN', true))->toBe('');

    $app = childWrite(['env' => ['TOKEN' => ['required' => true]]]);

    expect(childWriteValue($app, 'TOKEN', true))->toBe('production-token')
        ->and(childPreviewRow($app, 'TOKEN')->is_production_value_copy)->toBeTrue()
        ->and($this->adapter->read($app, $this->ctx)['env'])->toBe(['TOKEN' => ['required' => true]]);
});

it('leaves a new preview copy empty when previews do not use production values', function () {
    $desired = ['settings' => ['use_production_values_in_previews' => false], 'env' => ['TOKEN' => ['value' => 'secret']]];
    childWrite($desired);
    $app = childWrite($desired);

    expect(childWriteValue($app, 'TOKEN', true))->toBe('')
        ->and(childPreviewRow($app, 'TOKEN')->is_production_value_copy)->toBeFalse()
        ->and($this->adapter->read($app, $this->ctx)['env'])->toBe(['TOKEN' => ['value' => 'secret']]);
});

it('writes several named secret manager sources and removes the ones the file drops', function () {
    IntegrationToken::factory()->create(['team_id' => $this->fx['team']->id, 'provider' => 'doppler', 'name' => 'doppler-prod', 'capabilities' => ['secrets']]);
    IntegrationToken::factory()->create(['team_id' => $this->fx['team']->id, 'provider' => 'doppler', 'name' => 'doppler-urls', 'capabilities' => ['secrets']]);
    $list = [
        ['name' => 'urls', 'token' => 'doppler-urls', 'settings' => ['project' => 'urls', 'config' => 'prd']],
        ['name' => 'default', 'token' => 'doppler-prod'],
    ];

    $app = childWrite(['secret_manager' => $list]);

    expect($this->adapter->read($app, $this->ctx)['secret_manager'])->toBe([
        ['name' => 'default', 'token' => 'doppler-prod'],
        ['name' => 'urls', 'token' => 'doppler-urls', 'settings' => ['config' => 'prd', 'project' => 'urls']],
    ])
        ->and($this->adapter->read($app, $this->ctx))->toEqual($this->adapter->canonical('api', childWriteDesired(['secret_manager' => $list])))
        ->and($app->secretManagerLinks()->orderBy('name')->pluck('name')->all())->toBe(['default', 'urls']);

    $app = childWrite(['secret_manager' => ['token' => 'doppler-prod']]);

    expect($this->adapter->read($app, $this->ctx)['secret_manager'])->toBe(['token' => 'doppler-prod'])
        ->and($app->secretManagerLinks()->pluck('name')->all())->toBe(['default']);
});

it('keeps the object form for a list with only the default source', function () {
    IntegrationToken::factory()->create(['team_id' => $this->fx['team']->id, 'provider' => 'doppler', 'name' => 'doppler-prod', 'capabilities' => ['secrets']]);

    $app = childWrite(['secret_manager' => [['name' => 'default', 'token' => 'doppler-prod']]]);

    expect($this->adapter->read($app, $this->ctx)['secret_manager'])->toBe(['token' => 'doppler-prod']);
});

it('writes a reference to a named secret manager source and reads it back', function () {
    $app = childWrite(['env' => ['API_URL' => ['ref' => 'vault.urls.API_URL']]]);

    expect(childWriteValue($app, 'API_URL'))->toBe('{{vault.urls.API_URL}}')
        ->and($this->adapter->read($app, $this->ctx)['env']['API_URL'])->toBe(['ref' => 'vault.urls.API_URL']);
});

it('rejects a list of secret manager sources with invalid or duplicate names and foreign tokens', function () {
    IntegrationToken::factory()->create(['team_id' => $this->fx['team']->id, 'provider' => 'doppler', 'name' => 'doppler-prod', 'capabilities' => ['secrets']]);
    $other = projectConfigFixture();
    IntegrationToken::factory()->create(['team_id' => $other['team']->id, 'provider' => 'doppler', 'name' => 'foreign', 'capabilities' => ['secrets']]);

    $errors = $this->adapter->validate('api', childWriteDesired([
        'secret_manager' => [
            ['name' => 'urls', 'token' => 'doppler-prod'],
            ['name' => 'urls', 'token' => 'doppler-prod'],
            ['name' => 'Bad.Name', 'token' => 'doppler-prod'],
            ['token' => 'doppler-prod'],
            ['name' => 'other', 'token' => 'foreign'],
        ],
    ]), $this->ctx);

    expect(array_map(fn ($e) => $e->path, $errors))->toBe([
        'resources.api.secret_manager.1.name',
        'resources.api.secret_manager.2.name',
        'resources.api.secret_manager.3.name',
        'resources.api.secret_manager.4.token',
    ]);
});

it('rejects a vault reference to a source that the file does not link', function () {
    IntegrationToken::factory()->create(['team_id' => $this->fx['team']->id, 'provider' => 'doppler', 'name' => 'doppler-prod', 'capabilities' => ['secrets']]);

    $errors = $this->adapter->validate('api', childWriteDesired([
        'secret_manager' => [['name' => 'urls', 'token' => 'doppler-prod']],
        'env' => [
            'API_URL' => ['ref' => 'vault.urls.API_URL'],
            'BROKEN' => ['ref' => 'vault.nope.X'],
            'APP_KEY' => ['ref' => 'vault.APP_KEY'],
        ],
    ]), $this->ctx);

    expect(array_map(fn ($e) => $e->path, $errors))->toBe(['resources.api.env.BROKEN.ref', 'resources.api.env.APP_KEY.ref']);
});

it('rejects vault references in values that read a source the file does not link or that are malformed', function () {
    IntegrationToken::factory()->create(['team_id' => $this->fx['team']->id, 'provider' => 'doppler', 'name' => 'doppler-prod', 'capabilities' => ['secrets']]);

    $errors = $this->adapter->validate('api', childWriteDesired([
        'secret_manager' => [['name' => 'urls', 'token' => 'doppler-prod']],
        'env' => [
            'OK' => ['value' => 'https://{{vault.urls.HOST}}/api'],
            'MISSING' => ['value' => 'x-{{vault.nope.X}}'],
            'UPPER' => ['value' => '{{vault.URLS.HOST}}'],
            'PREVIEW' => ['value' => 'a', 'preview' => ['value' => '{{vault.nope.Y}}']],
        ],
    ]), $this->ctx);

    expect(array_map(fn ($e) => $e->path, $errors))->toBe([
        'resources.api.env.MISSING.value',
        'resources.api.env.UPPER.value',
        'resources.api.env.PREVIEW.preview.value',
    ]);
});

it('accepts service and database vault references in values and refs, and rejects the ones that read a source the file does not link', function (string $type, array $desired) {
    $errors = app(AdapterRegistry::class)->for($type)->validate('res', [
        ...$desired,
        'type' => $type,
        'server' => 'prod-1',
        'env' => [
            'URL' => ['value' => '{{vault.urls.URL}}'],
            'KEY' => ['value' => '{{vault.KEY}}'],
            'REF_URL' => ['ref' => 'vault.urls.URL'],
            'REF_KEY' => ['ref' => 'vault.KEY'],
        ],
    ], $this->ctx);

    expect(array_map(fn ($e) => $e->path, $errors))->toBe(['resources.res.env.URL.value', 'resources.res.env.REF_URL.ref']);
})->with([
    'service' => ['service', ['compose' => "services:\n  web:\n    image: 'nginx:alpine'\n"]],
    'database' => ['postgresql', []],
]);

it('writes the IP allowlist, rejects an invalid one, and keeps build secrets on for a new application', function () {
    expect($this->application->fresh()->settings->use_build_secrets)->toBeTrue();

    $app = childWrite(['ip_allowlist' => '10.0.0.0/8, 192.168.1.10']);
    expect($app->ip_allowlist)->toBe('10.0.0.0/8,192.168.1.10')
        ->and($this->adapter->read($app, $this->ctx)['ip_allowlist'])->toBe($this->adapter->canonical('api', childWriteDesired(['ip_allowlist' => '10.0.0.0/8, 192.168.1.10']))['ip_allowlist']);

    $errors = $this->adapter->validate('api', childWriteDesired(['ip_allowlist' => 'not-an-ip']), $this->ctx);
    expect(array_map(fn ($e) => $e->path, $errors))->toBe(['resources.api.ip_allowlist']);
});

it('reads back secret manager settings with empty values as the file has them', function () {
    IntegrationToken::factory()->create(['team_id' => $this->fx['team']->id, 'provider' => 'doppler', 'name' => 'doppler-prod', 'capabilities' => ['secrets']]);
    $desired = childWriteDesired(['secret_manager' => ['token' => 'doppler-prod', 'settings' => ['project' => 'api', 'config' => '']]]);

    $app = childWrite($desired);

    expect($this->adapter->read($app, $this->ctx)['secret_manager'])->toBe($this->adapter->canonical('api', $desired)['secret_manager']);
});

it('rejects restricted sources during planning and rechecks grants before replacing links', function () {
    $token = IntegrationToken::factory()->create(['team_id' => $this->ctx->teamId, 'provider' => 'doppler', 'name' => 'restricted', 'capabilities' => ['secrets']]);
    $desired = ['secret_manager' => ['token' => 'restricted']];
    $token->syncEnvironmentAccess([$this->ctx->environment->uuid]);
    expect($this->adapter->validate('api', childWriteDesired($desired), $this->ctx))->toBeEmpty();
    $token->syncEnvironmentAccess([]);
    $errors = $this->adapter->validate('api', childWriteDesired($desired), $this->ctx);
    expect(array_column($errors, 'path'))->toContain('resources.api.secret_manager.token');
    expect(fn () => childWrite($desired))->toThrow(LogicException::class, 'unavailable in this environment');
    expect($this->application->secretManagerLinks()->exists())->toBeFalse();
});
