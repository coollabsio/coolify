<?php

use App\Livewire\Source\Gitea\Change as GiteaChange;
use App\Livewire\Source\Gitlab\Change as GitlabChange;
use App\Models\GiteaApp;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Livewire\Features\SupportTesting\Testable;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner->id, ['role' => 'owner']);
});

/**
 * A connected source whose access token is due for a refresh.
 */
function makeConnectedSource(string $provider, Team $team, bool $systemWide = false): GiteaApp|GitlabApp
{
    $model = $provider === 'gitea' ? GiteaApp::class : GitlabApp::class;
    $htmlUrl = $provider === 'gitea' ? 'https://gitea.example.com' : 'https://gitlab.example.com';

    $source = $model::create([
        'name' => "Team {$provider}",
        'api_url' => $provider === 'gitea' ? "{$htmlUrl}/api/v1" : "{$htmlUrl}/api/v4",
        'html_url' => $htmlUrl,
        'custom_user' => 'git',
        'custom_port' => 22,
        'team_id' => $team->id,
        'is_system_wide' => $systemWide,
        'is_public' => false,
    ]);
    $source->forceFill([
        'client_id' => 'client-id',
        'client_secret' => 'client-secret',
        'access_token' => 'old-access-token',
        'refresh_token' => 'old-refresh-token',
        'expires_at' => time() - 60,
    ])->save();

    return $source;
}

function fakeSourceProvider(): void
{
    Http::fake([
        '*/oauth/access_token' => Http::response(['access_token' => 'new-access-token', 'refresh_token' => 'new-refresh-token', 'expires_in' => 3600]),
        '*/oauth/token' => Http::response(['access_token' => 'new-access-token', 'refresh_token' => 'new-refresh-token', 'expires_in' => 3600]),
        '*/user' => Http::response(['login' => 'provider-owner', 'username' => 'provider-owner']),
    ]);
}

function testSourceConnection(string $provider, GiteaApp|GitlabApp $source): Testable
{
    return $provider === 'gitea'
        ? Livewire::withQueryParams(['gitea_app_uuid' => $source->uuid])->test(GiteaChange::class)->call('testConnection')
        : Livewire::withQueryParams(['gitlab_app_uuid' => $source->uuid])->test(GitlabChange::class)->call('testConnection');
}

function expectSourceCredentialsUnchanged(GiteaApp|GitlabApp $source): void
{
    $source->refresh();
    expect($source->access_token)->toBe('old-access-token')
        ->and($source->refresh_token)->toBe('old-refresh-token');
    Http::assertNothingSent();
}

dataset('git sources', ['gitea', 'gitlab']);

test('member cannot test the connection of a team source', function (string $provider) {
    $source = makeConnectedSource($provider, $this->team);
    $member = User::factory()->create();
    $this->team->members()->attach($member->id, ['role' => 'member']);
    $this->actingAs($member);
    session(['currentTeam' => $this->team]);
    fakeSourceProvider();

    testSourceConnection($provider, $source)->assertNotDispatched('success');

    expectSourceCredentialsUnchanged($source);
})->with('git sources');

test('user of another team cannot test the connection of a system wide source', function (string $provider) {
    $source = makeConnectedSource($provider, $this->team, systemWide: true);
    $otherTeam = Team::factory()->create();
    $otherUser = User::factory()->create();
    $otherTeam->members()->attach($otherUser->id, ['role' => 'owner']);
    $this->actingAs($otherUser);
    session(['currentTeam' => $otherTeam]);
    fakeSourceProvider();

    testSourceConnection($provider, $source)->assertNotDispatched('success');

    expectSourceCredentialsUnchanged($source);
})->with('git sources');

test('team owner can test the connection of a team source', function (string $provider) {
    $source = makeConnectedSource($provider, $this->team);
    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);
    fakeSourceProvider();

    testSourceConnection($provider, $source)
        ->assertDispatched('success', 'Connection successful! Authenticated as: provider-owner');

    expect($source->refresh()->access_token)->toBe('new-access-token');
})->with('git sources');
