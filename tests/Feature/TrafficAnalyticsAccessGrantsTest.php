<?php

use App\Livewire\Analytics;
use App\Livewire\Dashboard\TrafficAnalytics;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use App\Services\SentinelTrafficClient;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

class AccessGrantsTrafficClient extends SentinelTrafficClient
{
    public int $reads = 0;

    protected function raw(string $url): string
    {
        $this->reads++;

        return str_contains($url, '/traffic/overview')
            ? json_encode(['requests' => 123, 'unique_visitors' => 12])
            : '[]';
    }
}

beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::forceCreate(['id' => 0]);
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'member']);
    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);

    $key = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $server = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => $key->id]);
    $server->settings()->update(['is_traffic_analytics_enabled' => true]);
    $this->client = new AccessGrantsTrafficClient($server);
    app()->bind(SentinelTrafficClient::class, fn () => $this->client);
});

function limitTrafficMemberToOneProject(Team $team, User $user): void
{
    $project = Project::factory()->create(['team_id' => $team->id]);
    $team->members()->updateExistingPivot($user->id, [
        'access' => json_encode([['scope' => 'project', 'uuid' => $project->uuid, 'levels' => ['read']]]),
    ]);
}

test('a member limited to some projects cannot load team traffic analytics', function (string $componentClass) {
    limitTrafficMemberToOneProject($this->team, $this->user);
    $this->actingAs($this->user->fresh());

    loadLazy(Livewire::test($componentClass))->assertForbidden();
    expect($this->client->reads)->toBe(0);
})->with([[Analytics::class], [TrafficAnalytics::class]]);

test('a member limited after mount cannot refresh team traffic from another team', function (string $componentClass) {
    $component = loadLazy(Livewire::test($componentClass))->assertSet('overview.requests', 123);
    $reads = $this->client->reads;

    limitTrafficMemberToOneProject($this->team, $this->user);
    $personalTeam = Team::factory()->create();
    $personalTeam->members()->attach($this->user->id, ['role' => 'owner']);
    $this->actingAs($this->user->fresh());
    session(['currentTeam' => $personalTeam]);

    $component->call('setRange', '7d')->assertForbidden();
    expect($this->client->reads)->toBe($reads);
})->with([[Analytics::class], [TrafficAnalytics::class]]);
