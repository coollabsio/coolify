<?php

use App\Livewire\Project\Shared\EnvironmentVariable\Show;
use App\Models\Application;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\SharedEnvironmentVariable;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    $this->user = User::factory()->create();
    $team = Team::factory()->create();
    $team->members()->attach($this->user, ['role' => 'owner']);
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $application = Application::factory()->create(['environment_id' => $environment->id]);
    $this->application = $application;
    $this->team = $team;
    $this->environmentVariable = EnvironmentVariable::create([
        'key' => 'TEST_VAR',
        'value' => 'test_value',
        'resourceable_type' => Application::class,
        'resourceable_id' => $application->id,
    ]);

    $this->actingAs($this->user);
});

test('environment variable editor closes only after a successful update', function () {
    Livewire::test(Show::class, ['env' => $this->environmentVariable, 'type' => 'application'])
        ->set('comment', 'Updated in the editor')
        ->call('submit')
        ->assertHasNoErrors()
        ->assertDispatched('environment-variable-updated', envId: $this->environmentVariable->id);
});

test('environment variable editor stays open when validation fails', function () {
    Livewire::test(Show::class, ['env' => $this->environmentVariable, 'type' => 'application'])
        ->set('valuesLoaded', true)
        ->set('is_required', true)
        ->set('value', '')
        ->call('submit')
        ->assertNotDispatched('environment-variable-updated');
});

test('editor keeps the stored empty form when saved without a visible change', function (?string $value) {
    $this->environmentVariable->update(['value' => $value]);

    Livewire::test(Show::class, ['env' => $this->environmentVariable->fresh(), 'type' => 'application'])
        ->call('loadValues')
        ->assertSet('value', $value)
        ->call('submit')
        ->assertHasNoErrors();

    expect($this->environmentVariable->fresh()->value)->toBe($value);
})->with([
    'null' => [null],
    'empty text' => [''],
]);

test('editor saves a text changed to empty as empty text', function () {
    Livewire::test(Show::class, ['env' => $this->environmentVariable, 'type' => 'application'])
        ->call('loadValues')
        ->set('value', '')
        ->call('submit')
        ->assertHasNoErrors();

    expect($this->environmentVariable->fresh()->value)->toBe('');
});

test('editor saves a comment on an empty variable and keeps its form', function (?string $value) {
    $this->environmentVariable->update(['value' => $value]);

    Livewire::test(Show::class, ['env' => $this->environmentVariable->fresh(), 'type' => 'application'])
        ->call('loadValues')
        ->set('comment', 'Keep the Compose default')
        ->call('submit')
        ->assertHasNoErrors();

    expect($this->environmentVariable->fresh()->value)->toBe($value)
        ->and($this->environmentVariable->fresh()->comment)->toBe('Keep the Compose default');
})->with([
    'null' => [null],
    'empty text' => [''],
]);

test('shared variable editor keeps an empty value when the comment changes', function () {
    $shared = SharedEnvironmentVariable::create([
        'key' => 'SHARED_EMPTY',
        'value' => '',
        'type' => 'team',
        'team_id' => $this->team->id,
    ]);

    Livewire::test(Show::class, ['env' => $shared, 'type' => 'team'])
        ->call('loadValues')
        ->set('comment', 'Shared note')
        ->call('submit')
        ->assertHasNoErrors();

    expect($shared->fresh()->value)->toBe('')
        ->and($shared->fresh()->comment)->toBe('Shared note');
});

test('required badge follows the stored value when the table row omits the value', function (?string $value, bool $expectedMissing) {
    $this->environmentVariable->update(['is_required' => true, 'value' => $value]);
    $tableRow = EnvironmentVariable::query()
        ->select(['id', 'uuid', 'key', 'is_preview', 'is_required', 'is_shown_once', 'resourceable_type', 'resourceable_id'])
        ->findOrFail($this->environmentVariable->id);

    Livewire::test(Show::class, ['env' => $tableRow, 'type' => 'application'])
        ->assertSet('is_really_required', $expectedMissing);
})->with([
    'value set in developer view' => ['set_in_developer_view', false],
    'empty value' => ['', true],
    'no value' => [null, true],
]);
