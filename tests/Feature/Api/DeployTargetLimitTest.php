<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Str;

uses(RefreshDatabase::class);

beforeEach(function () {
    Queue::fake();
    InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(['id' => 0], ['is_api_enabled' => true]));

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    $this->token = $this->user->createToken('deploy', ['deploy'], null, $this->team->id)->plainTextToken;
});

test('deploy rejects more than 100 targets before it looks any of them up', function (string $field, string $table) {
    $lookups = 0;
    DB::listen(function ($query) use (&$lookups, $table) {
        if (str_contains($query->sql, "\"{$table}\"")) {
            $lookups++;
        }
    });

    $this->withToken($this->token)
        ->postJson('/api/v1/deploy', [$field => implode(',', range(1, 101))])
        ->assertBadRequest()
        ->assertJsonPath('message', fn (string $message) => str_contains($message, 'Too many'));

    expect($lookups)->toBe(0);
})->with([
    'uuid' => ['uuid', 'applications'],
    'tag' => ['tag', 'tags'],
]);

test('deploy accepts 100 targets', function (string $field) {
    $this->withToken($this->token)
        ->postJson('/api/v1/deploy', [$field => implode(',', range(1, 100))])
        ->assertNotFound();
})->with(['uuid', 'tag']);

test('deploy counts a repeated target once', function (string $field, string $result) {
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::factory()->create([
        'server_id' => $server->id,
        'network' => 'coolify-'.Str::lower(Str::random(8)),
    ]);
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => StandaloneDocker::class,
    ]);
    $tag = Tag::create(['name' => 'production', 'team_id' => $this->team->id]);
    $application->tags()->attach($tag->id);

    $target = $field === 'uuid' ? $application->uuid : $tag->name;

    $this->withToken($this->token)
        ->postJson('/api/v1/deploy', [$field => implode(',', array_fill(0, 101, $target))])
        ->assertOk()
        ->assertJsonCount(1, $result);

    expect(ApplicationDeploymentQueue::where('application_id', $application->id)->count())->toBe(1);
})->with([
    'uuid' => ['uuid', 'deployments'],
    'tag' => ['tag', 'message'],
]);

test('deploy keeps tags that are different text with the same number', function () {
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::factory()->create(['server_id' => $server->id, 'network' => 'coolify-'.Str::lower(Str::random(8))]);
    $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $this->team->id])->id]);
    foreach (['1.0', '1.00'] as $name) {
        $application = Application::factory()->create([
            'environment_id' => $environment->id,
            'destination_id' => $destination->id,
            'destination_type' => StandaloneDocker::class,
        ]);
        $application->tags()->attach(Tag::create(['name' => $name, 'team_id' => $this->team->id])->id);
    }

    $this->withToken($this->token)
        ->postJson('/api/v1/deploy', ['tag' => '1.0,1.00'])
        ->assertOk();

    expect(ApplicationDeploymentQueue::count())->toBe(2);
});
