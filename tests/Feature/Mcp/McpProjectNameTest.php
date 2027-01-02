<?php

use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Once;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('app.maintenance.store', 'array');
    InstanceSettings::query()->delete();
    $settings = new InstanceSettings(['is_mcp_server_enabled' => true, 'is_api_enabled' => true]);
    $settings->id = 0;
    $settings->save();
    Once::flush();

    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user->id, ['role' => 'owner']);
    session(['currentTeam' => $team]);
    $this->withToken($user->createToken('mcp-project', ['write'])->plainTextToken)
        ->withHeader('Accept', 'application/json, text/event-stream');

    $this->project = Project::create(['name' => 'Example', 'team_id' => $team->id]);
    $this->environment = $this->project->environments()->sole();
});

function mcpProjectUpdate(string $action, array $data)
{
    $arguments = ['action' => $action, 'uuid' => test()->project->uuid, 'data' => $data];
    if ($action === 'update_environment') {
        $arguments['environment_name_or_uuid'] = test()->environment->uuid;
    }

    return test()->postJson('/mcp', [
        'jsonrpc' => '2.0',
        'id' => 1,
        'method' => 'tools/call',
        'params' => ['name' => 'manage_project', 'arguments' => $arguments],
    ])->assertOk();
}

dataset('project updates', [
    'project' => ['update', 'project'],
    'environment' => ['update_environment', 'environment'],
]);

test('manage_project rejects a blank or null name without saving changes', function (string $action, string $target, ?string $name) {
    $record = $this->$target;

    $response = mcpProjectUpdate($action, ['name' => $name, 'description' => 'Rejected']);

    $response->assertJsonPath('result.isError', true);
    expect($response->json('result.content.0.text'))->toContain('"name"');
    expect($record->fresh()->only('name', 'description'))->toBe($record->only('name', 'description'));
})->with('project updates')->with(['empty' => [''], 'whitespace' => ['   '], 'null' => [null]]);

test('manage_project updates only the description when the name is omitted', function (string $action, string $target) {
    $record = $this->$target;

    $response = mcpProjectUpdate($action, ['description' => 'Updated']);

    $response->assertJsonPath('result.isError', false);
    expect($record->fresh())->name->toBe($record->name)->description->toBe('Updated');
})->with('project updates');
