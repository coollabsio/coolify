<?php

use App\Actions\Service\StartService;
use App\Jobs\ApplicationDeploymentJob;
use App\Livewire\Tags\Show;
use App\Models\Application;
use App\Models\AuditEvent;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;
use Spatie\Activitylog\Models\Activity;

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->withoutDefer();
    Queue::fake();
    Bus::fake([ApplicationDeploymentJob::class]);
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0]));

    $this->user = User::factory()->create();
    $this->team = Team::factory()->create();
    $this->otherTeam = Team::factory()->create();
    $this->user->teams()->attach($this->team, ['role' => 'owner']);
    $this->user->teams()->attach($this->otherTeam, ['role' => 'owner']);
    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->first();
    $this->environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $this->team->id])->id]);
    $this->application = Application::factory()->create([
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
    ]);
});

test('a deploy is audited in the team of the application when the session is on another team', function () {
    session(['currentTeam' => $this->otherTeam]);

    queue_application_deployment($this->application, 'session-team-audit-deploy');

    expect(AuditEvent::query()->where('event', 'ui.application.deployed')->sole()->team_id)->toBe($this->team->id);
});

test('a tag redeploy from an open page is audited in the team of the resources after a team switch', function () {
    $tag = Tag::create(['name' => 'hello', 'team_id' => $this->team->id]);
    $this->application->tags()->attach($tag->id);
    $service = Service::factory()->create([
        'environment_id' => $this->environment->id,
        'server_id' => $this->server->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
    ]);
    $service->tags()->attach($tag->id);
    StartService::shouldRun()->once()->andReturn(new Activity);

    $component = Livewire::test(Show::class, ['tagName' => 'hello']);
    AuditEvent::query()->delete();
    session(['currentTeam' => $this->otherTeam]);
    $component->call('redeployAll')->assertDispatched('success');

    expect(AuditEvent::query()->orderBy('id')->get()->map->only(['team_id', 'event'])->all())->toBe([
        ['team_id' => $this->team->id, 'event' => 'api.deployment.triggered'],
        ['team_id' => $this->team->id, 'event' => 'api.service.deployed'],
    ]);
});
