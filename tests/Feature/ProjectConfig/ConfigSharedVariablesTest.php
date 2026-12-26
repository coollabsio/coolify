<?php

use App\Jobs\ApplyEnvironmentConfigJob;
use App\Models\EnvironmentConfigLink;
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

function sharedVariablesFile(array $service): string
{
    return json_encode([
        'version' => 1,
        'environments' => ['production' => ['branch' => 'main']],
        'resources' => ['web' => $service + ['type' => 'service', 'server' => 'prod-1', 'compose' => "services:\n  web:\n    image: nginx\n"]],
    ]);
}

function sharedVariablesApi(string $token, string $path, array $service)
{
    app('auth')->forgetGuards();

    return test()->withToken($token)->postJson("/api/v1{$path}", ['file' => sharedVariablesFile($service)]);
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

it('lets the user reference the variables of an environment that they can read', function () {
    $service = ['env' => ['A' => ['ref' => 'environment.SHARED'], 'B' => ['ref' => 'project.SHARED']]];

    sharedVariablesApi($this->writerToken, "/config/links/{$this->link->uuid}/apply", $service)->assertAccepted();
});
