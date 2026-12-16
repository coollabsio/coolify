<?php

use App\Events\ProxyStatusChanged;
use App\Events\ServerValidated;
use App\Events\ServiceStatusChanged;
use App\Livewire\ActivityMonitor;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Event;
use Livewire\Features\SupportLockedProperties\CannotUpdateLockedPropertyException;
use Livewire\Livewire;
use Spatie\Activitylog\Models\Activity;

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);

    $this->otherTeam = Team::factory()->create();
});

test('hydrateActivity blocks access to another teams activity via team_id', function () {
    $otherActivity = Activity::create([
        'log_name' => 'default',
        'description' => 'test activity',
        'properties' => ['team_id' => $this->otherTeam->id],
    ]);

    $this->actingAs($this->user);
    session(['currentTeam' => ['id' => $this->team->id]]);

    Livewire::test(ActivityMonitor::class)
        ->call('newMonitorActivity', $otherActivity->id)
        ->assertSet('activity', null);
});

test('hydrateActivity blocks an activity of the own team that has no resource or server', function () {
    $ownActivity = Activity::create([
        'log_name' => 'default',
        'description' => 'test activity',
        'properties' => ['team_id' => $this->team->id],
    ]);

    $this->actingAs($this->user);
    session(['currentTeam' => ['id' => $this->team->id]]);

    Livewire::test(ActivityMonitor::class)
        ->call('newMonitorActivity', $ownActivity->id)
        ->assertSet('activity', null);
});

test('hydrateActivity blocks access to activity without team_id or server_uuid', function () {
    $legacyActivity = Activity::create([
        'log_name' => 'default',
        'description' => 'legacy activity',
        'properties' => [],
    ]);

    $this->actingAs($this->user);
    session(['currentTeam' => ['id' => $this->team->id]]);

    Livewire::test(ActivityMonitor::class)
        ->call('newMonitorActivity', $legacyActivity->id)
        ->assertSet('activity', null);
});

test('hydrateActivity blocks access to activity from another teams server via server_uuid', function () {
    $otherServer = Server::factory()->create([
        'team_id' => $this->otherTeam->id,
    ]);

    $otherActivity = Activity::create([
        'log_name' => 'default',
        'description' => 'test activity',
        'properties' => ['team_id' => $this->otherTeam->id, 'server_uuid' => $otherServer->uuid],
    ]);

    $this->actingAs($this->user);
    session(['currentTeam' => ['id' => $this->team->id]]);

    Livewire::test(ActivityMonitor::class)
        ->call('newMonitorActivity', $otherActivity->id)
        ->assertSet('activity', null);
});

test('hydrateActivity allows access to activity from own teams server via server_uuid', function () {
    $ownServer = Server::factory()->create([
        'team_id' => $this->team->id,
    ]);

    $ownActivity = Activity::create([
        'log_name' => 'default',
        'description' => 'test activity',
        'properties' => ['team_id' => $this->team->id, 'server_uuid' => $ownServer->uuid],
    ]);

    $this->actingAs($this->user);
    session(['currentTeam' => ['id' => $this->team->id]]);

    $component = Livewire::test(ActivityMonitor::class)
        ->call('newMonitorActivity', $ownActivity->id);

    expect($component->get('activity'))->not->toBeNull();
    expect($component->get('activity')->id)->toBe($ownActivity->id);
});

test('hydrateActivity blocks access to activity of an own server that has no team_id', function () {
    $ownServer = Server::factory()->create([
        'team_id' => $this->team->id,
    ]);

    $legacyActivity = Activity::create([
        'log_name' => 'default',
        'description' => 'legacy activity',
        'properties' => ['server_uuid' => $ownServer->uuid],
    ]);

    $this->actingAs($this->user);
    session(['currentTeam' => ['id' => $this->team->id]]);

    Livewire::test(ActivityMonitor::class)
        ->call('newMonitorActivity', $legacyActivity->id)
        ->assertSet('activity', null);
});

test('hydrateActivity returns null for non-existent activity id', function () {
    $this->actingAs($this->user);
    session(['currentTeam' => ['id' => $this->team->id]]);

    Livewire::test(ActivityMonitor::class)
        ->call('newMonitorActivity', 99999)
        ->assertSet('activity', null);
});

test('activityId property is locked and cannot be set from client', function () {
    $otherActivity = Activity::create([
        'log_name' => 'default',
        'description' => 'test activity',
        'properties' => ['team_id' => $this->otherTeam->id],
    ]);

    $this->actingAs($this->user);
    session(['currentTeam' => ['id' => $this->team->id]]);

    // Attempting to set a #[Locked] property from the client should throw
    Livewire::test(ActivityMonitor::class)
        ->set('activityId', $otherActivity->id)
        ->assertStatus(500);
})->throws(CannotUpdateLockedPropertyException::class);

test('activity property is locked, so a client update cannot reload the activity of an old snapshot', function () {
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $activity = Activity::create([
        'log_name' => 'default',
        'description' => 'test activity',
        'properties' => ['team_id' => $this->team->id, 'server_uuid' => $server->uuid],
    ]);

    $this->actingAs($this->user);
    session(['currentTeam' => ['id' => $this->team->id]]);

    $component = Livewire::test(ActivityMonitor::class)
        ->call('newMonitorActivity', $activity->id);

    expect($component->get('activity')?->id)->toBe($activity->id);

    // The user is removed from the team, but still has the snapshot that names the activity.
    $this->team->members()->detach($this->user->id);
    auth()->setUser($this->user->fresh());

    $component->call('$refresh')->assertSet('activity', null);

    // Without the lock, Livewire would load the activity from the snapshot again for this update.
    $component->set('activity', null);
})->throws(CannotUpdateLockedPropertyException::class);

test('closing a process dialog clears the previous activity logs', function () {
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $activity = Activity::create([
        'log_name' => 'default',
        'description' => 'proxy restart activity',
        'properties' => ['team_id' => $this->team->id, 'server_uuid' => $server->uuid],
    ]);

    $this->actingAs($this->user);
    session(['currentTeam' => ['id' => $this->team->id]]);

    Livewire::test(ActivityMonitor::class)
        ->call('newMonitorActivity', $activity->id)
        ->assertSet('activityId', $activity->id)
        ->assertSet('isPollingActive', true)
        ->dispatch('processDialogClosed')
        ->assertSet('activityId', null)
        ->assertSet('activity', null)
        ->assertSet('isPollingActive', false);
});

describe('activity output of a resource', function () {
    beforeEach(function () {
        $this->server = Server::factory()->create(['team_id' => $this->team->id]);
        $destination = $this->server->standaloneDockers()->firstOrFail();
        $project = Project::factory()->create(['team_id' => $this->team->id]);
        $this->service = Service::factory()->create([
            'server_id' => $this->server->id,
            'destination_id' => $destination->id,
            'destination_type' => $destination->getMorphClass(),
            'environment_id' => $project->environments()->firstOrFail()->id,
        ]);
        $this->serviceActivity = Activity::create([
            'log_name' => 'default',
            'description' => 'service start',
            'properties' => [
                'team_id' => $this->team->id,
                'server_uuid' => $this->server->uuid,
                'type_uuid' => $this->service->uuid,
            ],
        ]);
        $this->serverActivity = Activity::create([
            'log_name' => 'default',
            'description' => 'proxy start',
            'properties' => ['team_id' => $this->team->id, 'server_uuid' => $this->server->uuid],
        ]);
    });

    test('a team member cannot read it', function (string $activity) {
        $member = User::factory()->create();
        $this->team->members()->attach($member->id, ['role' => 'member']);
        $this->actingAs($member);
        session(['currentTeam' => ['id' => $this->team->id]]);

        Livewire::test(ActivityMonitor::class)
            ->call('newMonitorActivity', $this->{$activity}->id)
            ->assertSet('activity', null);
    })->with(['serviceActivity', 'serverActivity']);

    test('a team admin can read it', function (string $activity) {
        $admin = User::factory()->create();
        $this->team->members()->attach($admin->id, ['role' => 'admin']);
        $this->actingAs($admin);
        session(['currentTeam' => ['id' => $this->team->id]]);

        $component = Livewire::test(ActivityMonitor::class)
            ->call('newMonitorActivity', $this->{$activity}->id);

        expect($component->get('activity')?->id)->toBe($this->{$activity}->id);
    })->with(['serviceActivity', 'serverActivity']);

    test('a member who owns another team cannot read it after switching to that team', function () {
        $member = User::factory()->create();
        $this->team->members()->attach($member->id, ['role' => 'member']);
        $this->otherTeam->members()->attach($member->id, ['role' => 'owner']);
        $this->actingAs($member);
        session(['currentTeam' => ['id' => $this->otherTeam->id]]);

        Livewire::test(ActivityMonitor::class)
            ->call('newMonitorActivity', $this->serviceActivity->id)
            ->assertSet('activity', null);
    });

    test('an admin of the resource team can read it while the session is on another team', function () {
        $admin = User::factory()->create();
        $this->team->members()->attach($admin->id, ['role' => 'admin']);
        $this->otherTeam->members()->attach($admin->id, ['role' => 'owner']);
        $this->actingAs($admin);
        session(['currentTeam' => ['id' => $this->otherTeam->id]]);

        $component = Livewire::test(ActivityMonitor::class)
            ->call('newMonitorActivity', $this->serviceActivity->id);

        expect($component->get('activity')?->id)->toBe($this->serviceActivity->id);
    });

    // The uuids of a deleted resource or server stay in its activities, and a server import can
    // create a service or server with a chosen uuid in another team.
    test('the owner of a team cannot read an activity of another team whose uuid is in use in the own team now', function (array $uuids) {
        $otherActivity = Activity::create([
            'log_name' => 'default',
            'description' => 'activity of the other team',
            'properties' => ['team_id' => $this->otherTeam->id, ...$uuids],
        ]);

        $this->actingAs($this->user);
        session(['currentTeam' => ['id' => $this->team->id]]);

        Livewire::test(ActivityMonitor::class)
            ->call('newMonitorActivity', $otherActivity->id)
            ->assertSet('activity', null);
    })->with([
        'service uuid' => [fn () => ['server_uuid' => 'deleted-server', 'type_uuid' => $this->service->uuid]],
        'server uuid' => [fn () => ['server_uuid' => $this->server->uuid, 'type_uuid' => 'deleted-database']],
        'service and server uuid' => [fn () => ['server_uuid' => $this->server->uuid, 'type_uuid' => $this->service->uuid]],
    ]);

    test('a team admin can read an activity of the own server while its resource uuid is in use in another team', function () {
        $otherServer = Server::factory()->create(['team_id' => $this->otherTeam->id]);
        $otherDestination = $otherServer->standaloneDockers()->firstOrFail();
        $otherService = Service::factory()->create([
            'server_id' => $otherServer->id,
            'destination_id' => $otherDestination->id,
            'destination_type' => $otherDestination->getMorphClass(),
            'environment_id' => Project::factory()->create(['team_id' => $this->otherTeam->id])->environments()->firstOrFail()->id,
        ]);
        $ownActivity = Activity::create([
            'log_name' => 'default',
            'description' => 'restore of a deleted database',
            'properties' => [
                'team_id' => $this->team->id,
                'server_uuid' => $this->server->uuid,
                'type_uuid' => $otherService->uuid,
            ],
        ]);

        $this->actingAs($this->user);
        session(['currentTeam' => ['id' => $this->team->id]]);

        $component = Livewire::test(ActivityMonitor::class)
            ->call('newMonitorActivity', $ownActivity->id);

        expect($component->get('activity')?->id)->toBe($ownActivity->id);
    });
});

test('the process status shows running until the activity ends, then its result', function (?int $exitCode, string $status) {
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $activity = Activity::create([
        'log_name' => 'default',
        'description' => 'proxy restart activity',
        'properties' => ['team_id' => $this->team->id, 'server_uuid' => $server->uuid],
    ]);

    $this->actingAs($this->user);
    session(['currentTeam' => ['id' => $this->team->id]]);

    $component = Livewire::test(ActivityMonitor::class)
        ->call('newMonitorActivity', $activity->id)
        ->assertSeeHtml('data-activity-status="running"');

    $activity->update(['properties' => $activity->properties->put('exitCode', $exitCode)]);

    $component->call('polling')
        ->assertSet('isPollingActive', $exitCode === null)
        ->assertSeeHtml("data-activity-status=\"{$status}\"");
})->with([
    'still running' => [null, 'running'],
    'succeeded' => [0, 'finished'],
    'failed' => [1, 'failed'],
]);

describe('event dispatched when an activity finishes', function () {
    beforeEach(function () {
        $this->server = Server::factory()->create(['team_id' => $this->team->id]);
        $this->activity = Activity::create([
            'log_name' => 'default',
            'description' => 'finished activity',
            'causer_id' => $this->user->id,
            'causer_type' => User::class,
            'properties' => ['team_id' => $this->team->id, 'server_uuid' => $this->server->uuid, 'exitCode' => 0],
        ]);
        ActivityMonitor::$eventDispatched = false;

        $this->actingAs($this->user);
        session(['currentTeam' => ['id' => $this->team->id]]);
    });

    test('the event properties are locked', function (string $property) {
        Livewire::test(ActivityMonitor::class)->set($property, ProxyStatusChanged::class);
    })->with(['eventToDispatch', 'eventData'])->throws(CannotUpdateLockedPropertyException::class);

    test('an event that is not allowed is not dispatched', function (string $event) {
        Event::fake([ProxyStatusChanged::class, ServerValidated::class]);

        Livewire::test(ActivityMonitor::class)
            ->call('newMonitorActivity', $this->activity->id, $event)
            ->assertSet('eventToDispatch', null)
            ->call('polling')
            ->assertNotDispatched($event);

        Event::assertNotDispatched(ProxyStatusChanged::class);
        Event::assertNotDispatched(ServerValidated::class);
    })->with([ProxyStatusChanged::class, ServerValidated::class, 'someOtherEvent']);

    test('an allowed application event is dispatched with the team of the activity and no client data', function () {
        Event::fake([ServiceStatusChanged::class]);

        Livewire::test(ActivityMonitor::class)
            ->call('newMonitorActivity', $this->activity->id, ServiceStatusChanged::class, $this->otherTeam->id)
            ->call('polling');

        Event::assertDispatched(ServiceStatusChanged::class, fn (ServiceStatusChanged $event) => $event->teamId === $this->team->id);
    });

    test('an allowed application event is dispatched once for an activity of the root team', function () {
        Event::fake([ServiceStatusChanged::class]);
        $rootTeam = Team::factory()->create(['id' => 0]);
        $rootTeam->members()->attach($this->user->id, ['role' => 'owner']);
        $server = Server::factory()->create(['team_id' => 0]);
        $activity = Activity::create([
            'log_name' => 'default',
            'description' => 'finished activity',
            'causer_id' => $this->user->id,
            'causer_type' => User::class,
            'properties' => ['team_id' => 0, 'server_uuid' => $server->uuid, 'exitCode' => 0],
        ]);
        session(['currentTeam' => ['id' => 0]]);

        Livewire::test(ActivityMonitor::class)
            ->call('newMonitorActivity', $activity->id, ServiceStatusChanged::class)
            ->call('polling')
            ->call('polling');

        Event::assertDispatchedTimes(ServiceStatusChanged::class, 1);
        Event::assertDispatched(ServiceStatusChanged::class, fn (ServiceStatusChanged $event) => $event->teamId === 0);
    });

    test('allowed browser events are dispatched with their data', function (string $event, mixed $data) {
        Livewire::test(ActivityMonitor::class)
            ->call('newMonitorActivity', $this->activity->id, $event, $data)
            ->call('polling')
            ->assertDispatched($event);
    })->with([
        ['activityFinished', null],
        ['prerequisitesInstalled', null],
        ['sysboxInstalled', null],
        ['init', 2],
    ]);
});
