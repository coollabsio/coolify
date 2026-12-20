<?php

use App\Http\Middleware\HandleInertiaRequests;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Once;

uses(RefreshDatabase::class);

/*
 * The Svelte versions of the dashboard Security and Backups tabs (Web\Fleet\SecurityController and BackupsController):
 * the page props and the JSON of the list state, with the access rules of the Livewire pages.
 */

beforeEach(function () {
    Once::flush();
    Cache::flush();
    Server::flushIdentityMap();
    config(['app.maintenance.store' => 'array', 'ui.stack' => null]);
    $this->withoutVite();
    InstanceSettings::forceCreate(['id' => 0]);
    Queue::fake();

    $this->team = Team::factory()->create(['show_boarding' => false]);
    $this->server = Server::factory()->create(['team_id' => $this->team->id, 'name' => 'db-server']);
    $this->destination = StandaloneDocker::query()->where('server_id', $this->server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'Shop']);
    $this->environment = Environment::query()->firstOrCreate(['project_id' => $this->project->id, 'name' => 'production']);
});

function dashboardTabUser(Team $team, string $role, ?array $access = null): User
{
    $user = User::factory()->create();
    $user->teams()->attach($team, ['role' => $role, 'access' => $access === null ? null : json_encode($access)]);

    return $user->fresh();
}

function dashboardTabDatabase(string $name, Environment $environment, StandaloneDocker $destination, array $attributes = []): StandalonePostgresql
{
    return StandalonePostgresql::forceCreate([
        'name' => $name, 'postgres_password' => 'secret', 'image' => 'postgres:16-alpine',
        'environment_id' => $environment->id,
        'destination_id' => $destination->id, 'destination_type' => $destination->getMorphClass(),
        ...$attributes,
    ]);
}

/** A Svelte (Inertia) visit by the user, with the session on the team. */
function dashboardTabVisit(User $user, Team $team): mixed
{
    test()->actingAs($user);
    session(['currentTeam' => $team]);

    return test()->withHeaders([
        'X-Inertia' => 'true',
        'X-Requested-With' => 'XMLHttpRequest',
        'X-Inertia-Version' => (string) app(HandleInertiaRequests::class)->version(request()),
    ]);
}

describe('security tab', function () {
    beforeEach(function () {
        $this->database = dashboardTabDatabase('orders-db', $this->environment, $this->destination, ['is_public' => true, 'public_port' => 5433]);
        $this->publicKey = 'resource-public-port-'.$this->database->uuid;
    });

    it('shows an admin the findings of the team, with a link to the database', function () {
        $response = dashboardTabVisit(dashboardTabUser($this->team, 'admin'), $this->team)
            ->get('/dashboard/security')
            ->assertOk()
            ->assertJsonPath('component', 'Fleet/Security');

        $rows = collect($response->json('props.listing.rows'))->keyBy('key');
        expect($rows[$this->publicKey])->toMatchArray([
            'severity' => 'medium',
            'title' => 'The database is configured with a public port',
            'detail' => 'Port 5433 is published on the server. A firewall can still block it.',
            'subject' => 'orders-db',
            'category' => 'Resources',
            'actionLabel' => 'Review',
            'actionUrl' => "/project/{$this->project->uuid}/environment/{$this->environment->uuid}/database/{$this->database->uuid}",
        ]);
        expect($response->json('props.listing.hasFindings'))->toBeTrue()
            ->and($response->json('props.listing.hasFilters'))->toBeFalse()
            ->and(collect($response->json('props.dashboardTabs'))->pluck('key'))->toContain('security');
    });

    it('filters the findings by category, severity, and search, and counts the severities of the other filters', function () {
        $admin = dashboardTabUser($this->team, 'admin');

        $team = dashboardTabVisit($admin, $this->team)->getJson('/dashboard/security/data?categories[]=team&severities[]=bogus')->assertOk();
        expect(collect($team->json('rows'))->pluck('key'))->not->toContain($this->publicKey)
            ->and($team->json('state.severities'))->toBe([])
            ->and($team->json('state.categories'))->toBe(['team']);

        $search = dashboardTabVisit($admin, $this->team)->getJson('/dashboard/security/data?search=ORDERS&severities[]=critical')->assertOk();
        expect($search->json('rows'))->toBe([])
            ->and($search->json('hasFilters'))->toBeTrue()
            ->and(collect($search->json('severityOptions'))->firstWhere('value', 'medium')['count'])->toBe(1)
            ->and(collect($search->json('severityOptions'))->firstWhere('value', 'critical')['count'])->toBe(0);

        $medium = dashboardTabVisit($admin, $this->team)->getJson('/dashboard/security/data?search=orders&severities[]=medium')->assertOk();
        expect(collect($medium->json('rows'))->pluck('key')->all())->toBe([$this->publicKey])
            ->and($medium->json('pagination.total'))->toBe(1);
    });

    it('refuses a member', function () {
        $member = dashboardTabUser($this->team, 'member');

        dashboardTabVisit($member, $this->team)->get('/dashboard/security')->assertForbidden();
        dashboardTabVisit($member, $this->team)->getJson('/dashboard/security/data')->assertForbidden();
    });

    it('shows the owner of another team only the findings of that team', function () {
        $other = Team::factory()->create(['show_boarding' => false]);

        $response = dashboardTabVisit(dashboardTabUser($other, 'owner'), $other)->getJson('/dashboard/security/data')->assertOk();

        expect(collect($response->json('rows'))->pluck('key'))->not->toContain($this->publicKey);
    });
});

describe('backups tab', function () {
    beforeEach(function () {
        $this->database = dashboardTabDatabase('orders-db', $this->environment, $this->destination);
    });

    it('shows a member the databases of the team without a backup', function () {
        $response = dashboardTabVisit(dashboardTabUser($this->team, 'member'), $this->team)
            ->get('/dashboard/backups')
            ->assertOk()
            ->assertJsonPath('component', 'Fleet/Backups');

        expect($response->json('props.listing.rows'))->toHaveCount(1)
            ->and($response->json('props.listing.rows.0'))->toMatchArray([
                'name' => 'orders-db',
                'place' => 'PostgreSQL · Shop / production',
                'server' => 'db-server',
                'statusLabel' => 'No backup',
                'notCovered' => true,
                'lastSuccess' => null,
                'schedules' => 0,
                'enabledSchedules' => 0,
                'destination' => '-',
                'url' => "/project/{$this->project->uuid}/environment/{$this->environment->uuid}/database/{$this->database->uuid}/backups",
            ])
            ->and($response->json('props.listing.serverOptions'))->toBe([['value' => $this->server->uuid, 'label' => 'db-server']])
            ->and($response->json('props.listing.projectOptions'))->toBe([['value' => $this->project->uuid, 'label' => 'Shop']]);
    });

    it('filters by status and keeps the status counts of the other filters', function () {
        $member = dashboardTabUser($this->team, 'member');

        $response = dashboardTabVisit($member, $this->team)
            ->getJson('/dashboard/backups/data?statuses[]=healthy&servers[]=unknown-server&projects[]='.$this->project->uuid)
            ->assertOk();

        expect($response->json('rows'))->toBe([])
            ->and($response->json('hasFilters'))->toBeTrue()
            ->and($response->json('state.servers'))->toBe([])
            ->and($response->json('state.projects'))->toBe([$this->project->uuid])
            ->and(collect($response->json('statusOptions'))->firstWhere('value', 'not_covered')['count'])->toBe(1);
    });

    it('shows a member with a project grant only the databases of that project', function () {
        $otherProject = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'Blog']);
        $otherEnvironment = Environment::query()->firstOrCreate(['project_id' => $otherProject->id, 'name' => 'production']);
        dashboardTabDatabase('blog-db', $otherEnvironment, $this->destination);
        $member = dashboardTabUser($this->team, 'member', [['scope' => 'project', 'uuid' => $otherProject->uuid, 'levels' => ['read']]]);

        $response = dashboardTabVisit($member, $this->team)->getJson('/dashboard/backups/data')->assertOk();

        expect(collect($response->json('rows'))->pluck('name')->all())->toBe(['blog-db']);
    });

    it('shows the owner of another team none of the databases of the team', function () {
        $other = Team::factory()->create(['show_boarding' => false]);

        $response = dashboardTabVisit(dashboardTabUser($other, 'owner'), $other)->getJson('/dashboard/backups/data')->assertOk();

        expect($response->json('rows'))->toBe([])
            ->and($response->json('hasResources'))->toBeFalse();
    });
});
