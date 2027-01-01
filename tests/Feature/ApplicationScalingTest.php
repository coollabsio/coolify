<?php

use App\Livewire\Project\Application\Scaling;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0]));
    $this->team = Team::factory()->create();
    $user = User::factory()->create();
    $this->team->members()->attach($user->id, ['role' => 'owner']);
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = $server->standaloneDockers()->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->application = Application::factory()->create([
        'environment_id' => Environment::factory()->create(['project_id' => $project->id])->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockerfile',
    ])->fresh();
    $this->actingAs($user);
    session(['currentTeam' => $this->team]);
});

it('saves the replicas', function () {
    Livewire::test(Scaling::class, ['application' => $this->application])
        ->set('replicas', 3)
        ->call('submit')
        ->assertHasNoErrors();

    expect($this->application->fresh()->replicas)->toBe(3);
});

it('does not let a member change the replicas', function () {
    $member = User::factory()->create();
    $this->team->members()->attach($member->id, ['role' => 'member']);
    $this->actingAs($member);

    Livewire::test(Scaling::class, ['application' => $this->application])
        ->set('replicas', 3)
        ->call('submit')
        ->assertForbidden();

    expect($this->application->fresh()->replicas)->toBe(1);
});

it('does not save replicas together with a setting that needs one container', function (Closure $change, string $reason) {
    $change($this->application);

    Livewire::test(Scaling::class, ['application' => $this->application->fresh()])
        ->assertSee($reason)
        ->set('replicas', 2)
        ->call('submit')
        ->assertDispatched('error');

    expect($this->application->fresh()->replicas)->toBe(1);
})->with([
    'host ports' => [fn (Application $application) => $application->update(['ports_mappings' => '8080:80']), 'Remove the port mappings'],
    'Docker Compose' => [fn (Application $application) => $application->update(['build_pack' => 'dockercompose']), 'in the Compose file'],
]);

it('saves the replicas when the unused cookie name is invalid, and keeps the stored cookie name', function (array $form) {
    $this->application->update(['replicas' => 3, 'is_sticky_session_enabled' => true, 'sticky_session_cookie_name' => 'app_replica']);

    $component = Livewire::test(Scaling::class, ['application' => $this->application->fresh()])
        ->set('stickySessionCookieName', 'Bad Name');
    foreach ($form as $property => $value) {
        $component->set($property, $value);
    }
    $component->call('submit')->assertHasNoErrors();

    $application = $this->application->fresh();
    expect($application->replicas)->toBe($form['replicas'] ?? 3)
        ->and($application->sticky_session_cookie_name)->toBe('app_replica');
})->with([
    'Client IP strategy' => [['loadBalancerStrategy' => 'client_ip', 'replicas' => 4]],
    'sticky sessions off' => [['isStickySessionEnabled' => false, 'replicas' => 4]],
    'one replica' => [['replicas' => 1]],
]);

it('does not save an invalid cookie name for sticky sessions in use', function (string $cookieName, string $message) {
    $this->application->update(['replicas' => 3, 'is_sticky_session_enabled' => true]);
    $savedName = $this->application->fresh()->sticky_session_cookie_name;

    $component = Livewire::test(Scaling::class, ['application' => $this->application->fresh()])
        ->set('stickySessionCookieName', $cookieName)
        ->call('submit')
        ->assertHasErrors(['stickySessionCookieName']);

    expect($component->errors()->first('stickySessionCookieName'))->toContain($message);

    expect($this->application->fresh()->sticky_session_cookie_name)->toBe($savedName);
})->with([
    'bad format' => ['Bad Name', 'start with a letter'],
    'too long' => [str_repeat('a', 65), '64 characters'],
]);

it('does not save a decimal number of replicas', function () {
    Livewire::test(Scaling::class, ['application' => $this->application])
        ->set('replicas', '2.5')
        ->call('submit')
        ->assertHasErrors(['replicas' => 'integer']);

    expect($this->application->fresh()->replicas)->toBe(1);
});

it('lets the user set the replicas back to 1 after a setting that needs one container', function () {
    $this->application->update(['replicas' => 3]);
    $this->application->update(['ports_mappings' => '8080:80']);

    Livewire::test(Scaling::class, ['application' => $this->application->fresh()])
        ->assertSet('replicas', 3)
        ->set('replicas', 2)
        ->call('submit')
        ->assertDispatched('error')
        ->set('replicas', 1)
        ->call('submit')
        ->assertDispatched('success');

    expect($this->application->fresh()->replicas)->toBe(1);
});
