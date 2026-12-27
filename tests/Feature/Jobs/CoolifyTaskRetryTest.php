<?php

use App\Enums\ProcessStatus;
use App\Jobs\CoolifyTask;
use App\Livewire\ActivityMonitor;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Queue\TimeoutExceededException;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    $team = Team::factory()->create();
    Server::factory()->create(['team_id' => $team->id]);

    $this->activity = activity()
        ->withProperties([
            'server_uuid' => Server::first()->uuid,
            'command' => 'echo "test"',
            'type' => 'inline',
            'status' => ProcessStatus::QUEUED->value,
        ])
        ->event('inline')
        ->log('[]');

    $this->job = new CoolifyTask(
        activity: $this->activity,
        ignore_errors: false,
        call_event_on_finish: null,
        call_event_data: null,
    );
});

test('has correct retry configuration', function () {
    expect($this->job->tries)->toBe(3)
        ->and($this->job->maxExceptions)->toBe(1)
        ->and($this->job->timeout)->toBe(600)
        ->and($this->job->backoff())->toBe([30, 90, 180]);
});

test('is queued on the high priority queue', function () {
    expect($this->job->queue)->toBe('high');
});

test('marks activity as error on permanent failure', function () {
    $exception = new RuntimeException('SSH connection failed');

    $this->job->failed($exception);

    $this->activity->refresh();
    $properties = $this->activity->properties;

    expect($properties['status'])->toBe(ProcessStatus::ERROR->value)
        ->and($properties['error'])->toBe('SSH connection failed')
        ->and($properties)->toHaveKey('failed_at');
});

test('marks activity as error with default message when exception is null', function () {
    $this->job->failed(null);

    $this->activity->refresh();
    $properties = $this->activity->properties;

    expect($properties['status'])->toBe(ProcessStatus::ERROR->value)
        ->and($properties['error'])->toBe('Job permanently failed');
});

test('a task that timed out shows its error and stops the log polling', function () {
    $server = Server::first();
    $user = User::factory()->create();
    $server->team->members()->attach($user->id, ['role' => 'owner']);
    $this->activity->properties = $this->activity->properties->merge(['team_id' => $server->team_id]);
    $this->activity->save();
    $this->actingAs($user);
    session(['currentTeam' => $server->team]);

    $monitor = Livewire::test(ActivityMonitor::class)->call('newMonitorActivity', $this->activity->id);
    $this->job->failed(new TimeoutExceededException('App\Jobs\CoolifyTask has timed out.'));

    $monitor->call('polling')
        ->assertSet('isPollingActive', false)
        ->assertSee('The command on the server timed out after 600 seconds.');
});
