<?php

use App\Jobs\ApplyEnvironmentConfigJob;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentVariable;
use App\Models\Service;
use App\Models\StandalonePostgresql;
use App\Models\User;
use App\Services\ProjectConfig\HeldDeployments;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

/*
 * A user who plans or applies a coolify.json can only add references to shared variables that they can read. The job
 * that applies the plan has no user, so the plan is the place that refuses the file.
 */

beforeEach(function () {
    Queue::fake([ApplyEnvironmentConfigJob::class]);
    app()->instance(HeldDeployments::class, new class extends HeldDeployments
    {
        public function restart(Model $resource, bool $created): void {}
    });
    $this->fx = projectConfigFixture();
    $this->link = EnvironmentConfigLink::factory()->create(['environment_id' => $this->fx['environment']->id, 'mode' => EnvironmentConfigLink::MODE_API])->fresh();
    $this->ownerToken = $this->fx['user']->createToken('owner', ['*'], teamId: $this->fx['team']->id)->plainTextToken;

    // Every level on the whole team, but no admin: cannot read the variables of the team and of its servers.
    $writer = User::factory()->create();
    $this->fx['team']->members()->attach($writer->id, ['role' => 'member', 'access' => json_encode([['scope' => 'team', 'levels' => ['root']]])]);
    $this->writerToken = $writer->createToken('writer', ['root'], teamId: $this->fx['team']->id)->plainTextToken;
});

function sharedVariablesFile(array $service, array $import = []): string
{
    return json_encode([
        'version' => 1,
        'environments' => ['production' => ['branch' => 'main'] + ($import === [] ? [] : ['import' => $import])],
        // A null removes the default value.
        'resources' => ['web' => array_filter($service + ['type' => 'service', 'server' => 'prod-1', 'compose' => "services:\n  web:\n    image: nginx\n"], fn (mixed $value) => $value !== null)],
    ]);
}

function sharedVariablesApi(string $token, string $path, array $service, array $import = [])
{
    app('auth')->forgetGuards();

    return test()->withToken($token)->postJson("/api/v1{$path}", ['file' => sharedVariablesFile($service, $import)]);
}

dataset('files with a new reference', [
    'a reference' => [['env' => ['A' => ['ref' => 'team.SECRET']]], 'resources.web.env.A', 'team.SECRET'],
    'a value' => [['env' => ['A' => ['value' => 'x {{ server.SECRET }}']]], 'resources.web.env.A', 'server.SECRET'],
    'a preview value' => [['env' => ['A' => ['value' => 'x', 'preview' => ['ref' => 'team.SECRET']]]], 'resources.web.env.A.preview', 'team.SECRET'],
    'a Compose file' => [['compose' => "services:\n  web:\n    image: nginx\n    environment:\n      - A={{team.SECRET}}\n"], 'resources.web.compose', 'team.SECRET'],
    'an escaped Compose value' => [['compose' => "services:\n  web:\n    image: nginx\n    environment:\n      A: \"\\u007b{team.SECRET}}\"\n"], 'resources.web.compose', 'team.SECRET'],
]);

it('refuses a file that uses a shared variable that the user cannot read', function (array $service, string $path, string $variable) {
    $refused = sharedVariablesApi($this->writerToken, "/config/links/{$this->link->uuid}/apply", $service)->assertUnprocessable();

    expect($refused->json('status'))->toBe('failed')
        ->and($refused->json('plan.errors'))->toBe([['path' => $path, 'message' => "You cannot reference the shared variable {$variable}, because you cannot read its value."]]);
    Queue::assertNotPushed(ApplyEnvironmentConfigJob::class);

    sharedVariablesApi($this->ownerToken, "/config/links/{$this->link->uuid}/apply", $service)->assertAccepted()->assertJsonPath('status', 'planned');
    Queue::assertPushed(ApplyEnvironmentConfigJob::class, 1);
})->with('files with a new reference');

it('shows the refused shared variable in a plan', function (array $service, string $path) {
    $path = [$path];

    expect(sharedVariablesApi($this->writerToken, "/environments/{$this->fx['environment']->uuid}/config/plan", $service)->assertOk()->json('errors.*.path'))->toBe($path)
        ->and(sharedVariablesApi($this->ownerToken, "/environments/{$this->fx['environment']->uuid}/config/plan", $service)->assertOk()->json('errors'))->toBe([]);
})->with('files with a new reference');

it('keeps a reference that the resource already has', function () {
    $service = ['env' => ['A' => ['ref' => 'team.SECRET']]];
    sharedVariablesApi($this->ownerToken, "/config/links/{$this->link->uuid}/apply", $service)->assertAccepted();
    // The worker has no user.
    app('auth')->forgetGuards();
    app()->call([new ApplyEnvironmentConfigJob($this->link->revisions()->sole()), 'handle']);
    expect($this->link->revisions()->sole()->status->value)->toBe('applied');

    sharedVariablesApi($this->writerToken, "/config/links/{$this->link->uuid}/apply", ['env' => [...$service['env'], 'B' => ['value' => 'new']]])
        ->assertAccepted()->assertJsonPath('status', 'planned');
    sharedVariablesApi($this->writerToken, "/config/links/{$this->link->uuid}/apply", ['env' => [...$service['env'], 'B' => ['ref' => 'team.OTHER']]])
        ->assertUnprocessable();
});

it('keeps the references in the saved values of a resource that the file adopts', function () {
    $compose = "services:\n  web:\n    image: nginx\n    environment:\n      - A={{team.SECRET}}\n";
    $service = Service::factory()->create([
        'environment_id' => $this->fx['environment']->id,
        'server_id' => $this->fx['server']->id,
        'destination_id' => $this->fx['destination']->id,
        'destination_type' => $this->fx['destination']->getMorphClass(),
        // A service from a template, whose Compose file is not a value of coolify.json.
        'service_type' => 'uptime-kuma',
        'docker_compose_raw' => $compose,
    ]);
    foreach ([[false, 'prefix {{team.SECRET}}'], [true, 'prefix {{team.PREVIEW}}']] as [$isPreview, $value]) {
        EnvironmentVariable::create(['key' => 'B', 'value' => $value, 'is_preview' => $isPreview, 'resourceable_type' => $service->getMorphClass(), 'resourceable_id' => $service->id]);
    }
    $plan = fn (array $file) => sharedVariablesApi($this->writerToken, "/environments/{$this->fx['environment']->uuid}/config/plan", $file, [['uuid' => $service->uuid, 'to' => 'web']])->assertOk()->json('errors.*.path');

    expect($plan(['env' => ['B' => ['value' => 'prefix {{team.SECRET}}', 'preview' => ['value' => 'prefix {{team.PREVIEW}}']]]]))->toBe([])
        ->and($plan(['compose' => $compose]))->toBe([])
        ->and($plan(['env' => ['B' => ['value' => 'prefix {{team.SECRET}} {{team.OTHER}}']]]))->toBe(['resources.web.env.B'])
        ->and($plan(['env' => ['C' => ['value' => 'prefix {{team.SECRET}}']]]))->toBe(['resources.web.env.C'])
        ->and($plan(['compose' => str_replace('SECRET', 'OTHER', $compose)]))->toBe(['resources.web.compose'])
        // A reference of the preview value only is new for production.
        ->and($plan(['env' => ['B' => ['value' => 'prefix {{team.PREVIEW}}']]]))->toBe(['resources.web.env.B']);
});

it('compares the production and the preview value of an adopted database with their own saved values', function (array $saved, array $entry, array $refused) {
    $database = StandalonePostgresql::create([
        'name' => 'db',
        'postgres_password' => 'secret',
        'environment_id' => $this->fx['environment']->id,
        'destination_id' => $this->fx['destination']->id,
        'destination_type' => $this->fx['destination']->getMorphClass(),
    ]);
    foreach ($saved as $isPreview => $value) {
        EnvironmentVariable::create(['key' => 'B', 'value' => $value, 'is_literal' => true, 'is_preview' => (bool) $isPreview, 'resourceable_type' => $database->getMorphClass(), 'resourceable_id' => $database->id]);
    }

    $response = sharedVariablesApi($this->writerToken, "/environments/{$this->fx['environment']->uuid}/config/plan", ['type' => 'postgresql', 'compose' => null, 'env' => ['B' => $entry]], [['uuid' => $database->uuid, 'to' => 'web']])->assertOk();

    expect($response->json('errors.*.path'))->toBe($refused)
        ->and($response->getContent())->not->toContain('saved-secret');
})->with([
    'the saved reference' => [['saved-secret {{team.SECRET}}'], ['value' => 'x {{team.SECRET}}'], []],
    'a preview that follows production' => [['saved-secret {{team.SECRET}}'], ['value' => 'x', 'preview' => ['value' => '{{team.SECRET}}']], []],
    'another reference' => [['saved-secret {{team.SECRET}}'], ['value' => '{{team.OTHER}}'], ['resources.web.env.B']],
    'a reference split over both saved values' => [['saved-secret {{', 'team.SECRET}}'], ['value' => '{{team.SECRET}}', 'preview' => ['value' => '{{team.SECRET}}']], ['resources.web.env.B', 'resources.web.env.B.preview']],
]);

it('lets the user reference the variables of an environment that they can read', function () {
    $service = ['env' => ['A' => ['ref' => 'environment.SHARED'], 'B' => ['ref' => 'project.SHARED']]];

    sharedVariablesApi($this->writerToken, "/config/links/{$this->link->uuid}/apply", $service)->assertAccepted();
});
