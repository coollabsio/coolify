<?php

use App\Livewire\GlobalSearch;
use App\Livewire\Project\New\Select;
use App\Livewire\Project\Resource\Create;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\StandaloneMongodb;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Routing\Events\RouteMatched;
use Illuminate\Support\Facades\Event;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->withoutVite();
    Server::flushIdentityMap();
    InstanceSettings::forceCreate(['id' => 0]);
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->user->teams()->attach($this->team, ['role' => 'admin']);
    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
    $this->query = [
        'type' => 'postgresql',
        'destination' => $this->destination->uuid,
        'server_id' => $this->server->id,
        'database_image' => 'postgres:18-alpine',
    ];
    Event::listen(RouteMatched::class, function (RouteMatched $event) {
        $event->route->setParameter('project_uuid', $this->project->uuid);
        $event->route->setParameter('environment_uuid', $this->environment->uuid);
    });
});

function chooseDatabaseImageOnSelectPage(object $test, string $image): void
{
    Livewire::test(Select::class)
        ->call('loadServers')
        ->set('type', 'postgresql')
        ->call('setServer', $test->server->id)
        ->call('setDatabaseImage', $image)
        ->assertRedirect(route('project.resource.create', [
            'project_uuid' => $test->project->uuid,
            'environment_uuid' => $test->environment->uuid,
        ] + $test->query));
}

test('a link to the create page creates nothing when the page loads', function () {
    Livewire::withQueryParams($this->query)
        ->test(Create::class)
        ->call('createChosenResource');

    expect(StandalonePostgresql::count())->toBe(0);
});

test('the create page shows the logo of the service for each theme', function () {
    $logo = service_logo_urls('svgs/ghost.svg');

    Livewire::withQueryParams(['type' => 'one-click-service-ghost'] + $this->query)
        ->test(Create::class)
        ->assertSee($logo['logo'], false)
        ->assertSee($logo['logo_dark'], false);
});

test('a link to the create page creates the resource after the user confirms it', function () {
    Livewire::withQueryParams($this->query)
        ->test(Create::class)
        ->call('createResource')
        ->assertRedirect();

    expect(StandalonePostgresql::where('environment_id', $this->environment->id)->value('image'))->toBe('postgres:18-alpine');
});

test('a resource chosen on the select page is created when the create page loads, once', function () {
    chooseDatabaseImageOnSelectPage($this, 'postgres:18-alpine');

    Livewire::withQueryParams($this->query)
        ->test(Create::class)
        ->call('createChosenResource')
        ->assertRedirect();
    Livewire::withQueryParams($this->query)
        ->test(Create::class)
        ->call('createChosenResource');

    expect(StandalonePostgresql::where('environment_id', $this->environment->id)->count())->toBe(1);
});

test('a choice on the select page does not confirm a link to a different image', function () {
    chooseDatabaseImageOnSelectPage($this, 'postgres:18-alpine');

    Livewire::withQueryParams(['database_image' => 'example.com/other:18'] + $this->query)
        ->test(Create::class)
        ->call('createChosenResource');

    expect(StandalonePostgresql::count())->toBe(0);
});

test('a resource chosen in the global search is created when the create page loads', function () {
    $query = ['type' => 'mongodb', 'destination' => $this->destination->uuid, 'server_id' => $this->server->id];

    Livewire::test(GlobalSearch::class)
        ->set('selectedResourceType', 'mongodb')
        ->set('selectedServerId', $this->server->id)
        ->set('selectedDestinationUuid', $this->destination->uuid)
        ->set('selectedProjectUuid', $this->project->uuid)
        ->call('selectEnvironment', $this->environment->uuid)
        ->assertRedirect(route('project.resource.create', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
        ] + $query));

    Livewire::withQueryParams($query)
        ->test(Create::class)
        ->call('createChosenResource')
        ->assertRedirect();

    expect(StandaloneMongodb::where('environment_id', $this->environment->id)->count())->toBe(1);
});

function paletteChoice(object $test, string $type): array
{
    return [
        'type' => $type,
        'server' => $test->server->id,
        'destination' => $test->destination->uuid,
        'project' => $test->project->uuid,
        'environment' => $test->environment->uuid,
    ];
}

test('the Svelte command palette creates a database immediately when no image choice is needed', function () {
    $this->team->update(['show_boarding' => false]);
    $response = $this->postJson(route('shell.search.choose'), paletteChoice($this, 'mongodb'))->assertOk();

    $database = StandaloneMongodb::where('environment_id', $this->environment->id)->sole();
    $response->assertJsonPath('redirect', route('project.database.configuration', [
        'project_uuid' => $this->project->uuid,
        'environment_uuid' => $this->environment->uuid,
        'database_uuid' => $database->uuid,
    ]));
});

test('creates the selected service in the Svelte command palette without a second request', function () {
    $this->team->update(['show_boarding' => false]);
    $response = $this->postJson(route('shell.search.choose'), paletteChoice($this, 'one-click-service-cassandra'))->assertOk();

    $service = Service::where('environment_id', $this->environment->id)->sole();
    expect($service->service_type)->toBe('cassandra');
    $response->assertJsonPath('redirect', route('project.service.configuration', [
        'project_uuid' => $this->project->uuid,
        'environment_uuid' => $this->environment->uuid,
        'service_uuid' => $service->uuid,
    ]));
});

test('the Svelte command palette keeps the target when more setup is required', function (string $type) {
    $this->team->update(['show_boarding' => false]);
    $this->postJson(route('shell.search.choose'), paletteChoice($this, $type))
        ->assertOk()
        ->assertJsonPath('redirect', route('project.resource.create', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'type' => $type,
            'destination' => $this->destination->uuid,
            'server_id' => $this->server->id,
        ], absolute: false));
})->with(['postgresql', 'redis', 'public']);

test('the Svelte command palette rejects a destination on another team', function () {
    $this->team->update(['show_boarding' => false]);
    $server = Server::factory()->create(['team_id' => Team::factory()->create()->id]);
    $choice = paletteChoice($this, 'mongodb');
    $choice['destination'] = StandaloneDocker::where('server_id', $server->id)->sole()->uuid;

    $this->postJson(route('shell.search.choose'), $choice)->assertNotFound();
    expect(StandaloneMongodb::where('environment_id', $this->environment->id)->exists())->toBeFalse();
});
