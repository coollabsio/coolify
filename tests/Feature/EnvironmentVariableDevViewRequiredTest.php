<?php

use App\Livewire\Project\Shared\EnvironmentVariable\All;
use App\Models\Application;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

it('keeps both variable sets when a required value is empty', function (bool $preview) {
    InstanceSettings::forceCreate(['id' => 0]);
    $user = User::factory()->create();
    $team = Team::factory()->create();
    $team->members()->attach($user, ['role' => 'owner']);
    $this->actingAs($user);
    session(['currentTeam' => $team]);

    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $app = Application::factory()->create(['environment_id' => $environment->id]);
    $required = EnvironmentVariable::create([
        'resourceable_type' => Application::class,
        'resourceable_id' => $app->id,
        'key' => 'TOKEN',
        'value' => 'original',
        'is_required' => true,
        'is_preview' => $preview,
        'order' => 7,
    ]);

    foreach (['LOCKED' => ['is_shown_once' => true], 'MULTI' => ['is_multiline' => true], 'SERVICE_URL_WEB' => []] as $key => $flags) {
        EnvironmentVariable::create([
            'resourceable_type' => Application::class,
            'resourceable_id' => $app->id,
            'key' => $key,
            'value' => 'protected',
            'is_required' => true,
            'is_preview' => $preview,
            ...$flags,
        ]);
    }

    $ignored = "LOCKED=\nMULTI=\nSERVICE_URL_WEB=\n";
    Livewire::test(All::class, ['resource' => $app])
        ->call('loadEnvironmentVariables')
        ->call('switch')
        ->set('variables', ($preview ? '' : $ignored)."NEW_KEY=changed\nTOKEN=".($preview ? 'valid' : ''))
        ->set('variablesPreview', $ignored.'TOKEN=')
        ->call('submit')
        ->assertDispatched('error', ($preview ? 'Preview deployments: ' : '').'TOKEN: Required environment variables cannot be empty.');

    expect($required->refresh()->value)->toBe('original')
        ->and($required->order)->toBe(7)
        ->and($app->environment_variables()->where('key', 'NEW_KEY')->exists())->toBeFalse();
})->with([false, true]);
