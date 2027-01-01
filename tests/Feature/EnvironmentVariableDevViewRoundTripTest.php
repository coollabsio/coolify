<?php

use App\Livewire\Project\Shared\EnvironmentVariable\All;
use App\Livewire\SharedVariables\Team\Index;
use App\Models\Application;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\SharedEnvironmentVariable;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);

    $this->user = User::factory()->create();
    $this->team = Team::factory()->create();
    $this->team->members()->attach($this->user, ['role' => 'owner']);
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
    $this->application = Application::factory()->create(['environment_id' => $this->environment->id]);

    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
});

$values = [
    'QUOTED' => '"abc"',
    'SINGLE_QUOTED' => "'\$FOO'",
    'HASH' => 'value #not-a-comment',
    'BOTH_QUOTES' => '\'"Company :: App" <noreply@example.com>\'',
];

it('keeps values unchanged when the developer view is saved without edits', function () use ($values) {
    foreach ($values as $key => $value) {
        EnvironmentVariable::create([
            'key' => $key,
            'value' => $value,
            'is_literal' => true,
            'resourceable_type' => Application::class,
            'resourceable_id' => $this->application->id,
        ]);
    }

    $component = Livewire::test(All::class, ['resource' => $this->application])
        ->call('loadEnvironmentVariables')
        ->call('switch');

    $component->call('submit')->assertHasNoErrors();
    $component->call('submit')->assertHasNoErrors();

    expect($this->application->environment_variables()->whereIn('key', array_keys($values))->orderBy('id')->get()->pluck('value', 'key')->all())->toBe($values)
        ->and($this->application->environment_variables()->whereIn('key', array_keys($values))->whereNotNull('comment')->count())->toBe(0)
        ->and($component->get('variables'))->toContain("QUOTED='\"abc\"'")
        ->and($component->get('variables'))->toContain('BOTH_QUOTES=(Value cannot be shown in this view, edit in normal view)');
});

it('keeps shared variable values unchanged when the developer view is saved without edits', function () use ($values) {
    foreach ($values as $key => $value) {
        SharedEnvironmentVariable::create([
            'key' => $key,
            'value' => $value,
            'type' => 'team',
            'team_id' => $this->team->id,
        ]);
    }

    $component = Livewire::test(Index::class)->call('switch');

    $component->call('submit')->assertHasNoErrors();
    $component->call('submit')->assertHasNoErrors();

    // Compare by key: the read order of the rows is not part of the behavior.
    expect($this->team->environment_variables()->orderBy('key')->get()->pluck('value', 'key')->all())->toBe(collect($values)->sortKeys()->all());
});

it('keeps null and empty text variables unchanged when the developer view is saved without edits', function () {
    EnvironmentVariable::query()->delete();
    $nullVariable = EnvironmentVariable::create([
        'key' => 'NULL_VALUE',
        'value' => null,
        'resourceable_type' => Application::class,
        'resourceable_id' => $this->application->id,
    ]);
    $emptyVariable = EnvironmentVariable::create([
        'key' => 'EMPTY_VALUE',
        'value' => '',
        'resourceable_type' => Application::class,
        'resourceable_id' => $this->application->id,
    ]);

    $component = Livewire::test(All::class, ['resource' => $this->application])
        ->call('loadEnvironmentVariables')
        ->call('switch');

    expect($component->get('variables'))->toBe("NULL_VALUE=\nEMPTY_VALUE=");

    $component->call('submit')->assertHasNoErrors();
    $component->call('submit')->assertHasNoErrors();

    expect($nullVariable->fresh()->value)->toBeNull()
        ->and(DB::table('environment_variables')->where('id', $nullVariable->id)->value('value'))->toBeNull()
        ->and($emptyVariable->fresh()->value)->toBe('')
        ->and(DB::table('environment_variables')->where('id', $emptyVariable->id)->value('value'))->not->toBeNull();
});

it('saves comments and flags on empty variables and keeps their empty form', function (?string $value) {
    $variable = EnvironmentVariable::create([
        'key' => 'EMPTY_VALUE',
        'value' => $value,
        'resourceable_type' => Application::class,
        'resourceable_id' => $this->application->id,
    ]);

    Livewire::test(All::class, ['resource' => $this->application])
        ->call('loadEnvironmentVariables')
        ->call('switch')
        ->set('variables', "# coolify: literal\nEMPTY_VALUE= # keep the default")
        ->call('submit')
        ->assertHasNoErrors();

    expect($variable->fresh()->value)->toBe($value)
        ->and(DB::table('environment_variables')->where('id', $variable->id)->value('value') === null)->toBe($value === null)
        ->and($variable->fresh()->comment)->toBe('keep the default')
        ->and($variable->fresh()->is_literal)->toBeTrue();
})->with([
    'null' => [null],
    'empty text' => [''],
]);

it('saves changes between empty and non-empty values in the developer view', function () {
    $textVariable = EnvironmentVariable::create([
        'key' => 'TEXT_VALUE',
        'value' => 'before',
        'resourceable_type' => Application::class,
        'resourceable_id' => $this->application->id,
    ]);
    $emptyVariable = EnvironmentVariable::create([
        'key' => 'EMPTY_VALUE',
        'value' => '',
        'resourceable_type' => Application::class,
        'resourceable_id' => $this->application->id,
    ]);

    Livewire::test(All::class, ['resource' => $this->application])
        ->call('loadEnvironmentVariables')
        ->call('switch')
        ->set('variables', "TEXT_VALUE=\nEMPTY_VALUE=after\nNEW_EMPTY=")
        ->call('submit')
        ->assertHasNoErrors();

    expect($textVariable->fresh()->value)->toBe('')
        ->and($emptyVariable->fresh()->value)->toBe('after')
        ->and($this->application->environment_variables()->where('key', 'NEW_EMPTY')->firstOrFail()->value)->toBe('');
});

it('lists the variables in the developer view in creation order after one of them is changed', function () {
    if (DB::connection()->getDriverName() === 'pgsql') {
        // Production can scan the table instead of the index, which returns rows in storage order.
        DB::unprepared('SET LOCAL enable_indexscan = off; SET LOCAL enable_bitmapscan = off; SET LOCAL enable_indexonlyscan = off');
    }
    EnvironmentVariable::query()->delete();
    foreach (['FIRST' => 'one', 'SECOND' => 'two', 'THIRD' => 'three'] as $key => $value) {
        EnvironmentVariable::create([
            'key' => $key,
            'value' => $value,
            'resourceable_type' => Application::class,
            'resourceable_id' => $this->application->id,
        ]);
    }
    // An update writes a new row version, which PostgreSQL stores after the other rows.
    EnvironmentVariable::query()->where('key', 'FIRST')->where('is_preview', false)->firstOrFail()->update(['value' => 'changed']);

    $component = Livewire::test(All::class, ['resource' => $this->application])
        ->call('loadEnvironmentVariables')
        ->call('switch');

    expect($component->get('variables'))->toBe("FIRST=changed\nSECOND=two\nTHIRD=three");
});
