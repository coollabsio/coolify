<?php

use App\Enums\ProxyTypes;
use App\Livewire\Project\Database\BackupExecutions;
use App\Livewire\Project\Database\Sqlite\ConnectApplication;
use App\Livewire\Project\Shared\EnvironmentVariable\Show as EnvironmentVariableShow;
use App\Livewire\Project\Shared\SecretManagerLinks;
use App\Livewire\Project\Shared\Storages\All as StorageList;
use App\Livewire\Server\Proxy;
use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\LocalPersistentVolume;
use App\Models\Project;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceDatabase;
use App\Models\StandaloneSqlite;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Exceptions\MethodNotFoundException;
use Livewire\Features\SupportComputed\CannotCallComputedDirectlyException;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::forceCreate(['id' => 0]);

    $this->team = Team::factory()->create();
    $this->proxyConfiguration = "services:\n  traefik:\n    image: traefik:v3.6\n    environment:\n      - CF_DNS_API_TOKEN=zzfix-cloudflare-secret\n    ports:\n      - '80:80'\n";
    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'proxy' => [
            'type' => ProxyTypes::TRAEFIK->value,
            'status' => 'exited',
            'last_saved_proxy_configuration' => $this->proxyConfiguration,
        ],
    ]);
});

function actingAsProxyTeamUser(Team $team, string $role): User
{
    $user = User::factory()->create();
    $team->members()->attach($user->id, ['role' => $role]);
    test()->actingAs($user);
    session(['currentTeam' => $team]);

    return $user;
}

/**
 * An application on the server, as the resource pages of the team show it.
 */
function createApplicationOnProxyServer(Server $server): Application
{
    $destination = $server->standaloneDockers()->firstOrFail();

    return Application::factory()->create([
        'environment_id' => Project::factory()->create(['team_id' => $server->team_id])->environments()->firstOrFail()->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
}

it('does not load the proxy configuration for a team member', function () {
    actingAsProxyTeamUser($this->team, 'member');

    $component = Livewire::test(Proxy::class, ['server' => $this->server])
        ->call('loadProxyConfiguration')
        ->assertOk()
        ->assertNotDispatched('error')
        ->assertSet('proxySettings', null);

    expect($component->html())->not->toContain('zzfix-cloudflare-secret');
});

it('loads the proxy configuration for a team admin', function () {
    actingAsProxyTeamUser($this->team, 'admin');

    Livewire::test(Proxy::class, ['server' => $this->server])
        ->call('loadProxyConfiguration')
        ->assertSet('proxySettings', $this->proxyConfiguration);
});

it('does not return the resource of an environment variable, with its server, to the browser', function () {
    actingAsProxyTeamUser($this->team, 'member');
    $application = createApplicationOnProxyServer($this->server);
    $variable = EnvironmentVariable::create([
        'key' => 'APP_NAME',
        'value' => 'shop',
        'is_preview' => false,
        'resourceable_type' => $application->getMorphClass(),
        'resourceable_id' => $application->id,
    ]);

    $component = Livewire::test(EnvironmentVariableShow::class, ['env' => $variable, 'type' => 'application'])
        ->assertOk();

    expect($component->instance()->resource->is($application))->toBeTrue()
        ->and($component->html())->not->toContain('zzfix-cloudflare-secret')
        ->and(fn () => $component->call('getResourceProperty'))->toThrow(MethodNotFoundException::class)
        ->and(fn () => $component->call('resource'))->toThrow(CannotCallComputedDirectlyException::class);
});

it('does not return the server of a backup to the browser', function () {
    actingAsProxyTeamUser($this->team, 'member');
    $application = createApplicationOnProxyServer($this->server);
    $service = Service::factory()->create([
        'environment_id' => $application->environment_id,
        'server_id' => $this->server->id,
        'destination_id' => $application->destination_id,
        'destination_type' => $application->destination_type,
    ]);
    $database = ServiceDatabase::create([
        'service_id' => $service->id,
        'name' => 'postgres',
        'image' => 'postgres:16-alpine',
        'custom_type' => 'postgresql',
    ]);
    $backup = ScheduledDatabaseBackup::create([
        'team_id' => $this->team->id,
        'frequency' => 'daily',
        'database_id' => $database->id,
        'database_type' => $database->getMorphClass(),
    ]);
    ScheduledDatabaseBackupExecution::create([
        'scheduled_database_backup_id' => $backup->id,
        'status' => 'success',
        'database_name' => 'shop-database',
    ]);

    // The view reads the server for the timezone of each execution.
    $component = Livewire::test(BackupExecutions::class, ['backup' => $backup])
        ->assertOk()
        ->assertSee('shop-database');

    expect($component->html())->not->toContain('zzfix-cloudflare-secret')
        ->and(fn () => $component->call('server'))->toThrow(MethodNotFoundException::class);
});

it('does not return the volumes of a SQLite database, with the applications that mount them and their server, to the browser', function () {
    actingAsProxyTeamUser($this->team, 'member');
    $application = createApplicationOnProxyServer($this->server);
    $sqlite = StandaloneSqlite::create([
        'name' => 'app-sqlite',
        'image' => 'peakimages/sqlite:3.54.1-v0.2.0',
        'environment_id' => $application->environment_id,
        'destination_id' => $application->destination_id,
        'destination_type' => $application->destination_type,
    ]);
    LocalPersistentVolume::create([
        'name' => 'sqlite-data-'.$sqlite->uuid,
        'mount_path' => '/app/database',
        'resource_id' => $application->id,
        'resource_type' => $application->getMorphClass(),
        'standalone_sqlite_id' => $sqlite->id,
    ]);

    $connections = Livewire::test(ConnectApplication::class, ['database' => $sqlite])
        ->assertOk()
        ->assertSee('/app/database');

    expect($connections->html())->not->toContain('zzfix-cloudflare-secret')
        ->and(fn () => $connections->call('getConnectionsProperty'))->toThrow(MethodNotFoundException::class)
        ->and(fn () => $connections->call('connections'))->toThrow(CannotCallComputedDirectlyException::class);

    // The storage list of the application loads the database of each volume.
    $storages = Livewire::test(StorageList::class, ['resource' => $application])
        ->assertOk()
        ->assertSee('sqlite-data-'.$sqlite->uuid);

    expect($storages->html())->not->toContain('zzfix-cloudflare-secret')
        ->and(fn () => $storages->call('getStoragesProperty'))->toThrow(MethodNotFoundException::class)
        ->and(fn () => $storages->call('storages'))->toThrow(CannotCallComputedDirectlyException::class);
});

it('does not return the secret manager source of a resource to a member', function () {
    actingAsProxyTeamUser($this->team, 'member');
    $application = createApplicationOnProxyServer($this->server);
    $token = IntegrationToken::query()->create([
        'team_id' => $this->team->id,
        'provider' => 'vault',
        'name' => 'Vault',
        'token' => 'hvs.token',
        'capabilities' => ['secrets'],
        'metadata' => ['base_url' => 'https://zzfix-user:zzfix-pass@vault.internal:8200'],
    ]);
    $application->secretManagerLink()->create(['integration_token_id' => $token->id, 'settings' => ['mount' => 'secret', 'path' => 'shop']]);

    $component = Livewire::test(SecretManagerLinks::class, ['resource' => $application])
        ->set('integration_token_uuid', $token->uuid);

    expect(fn () => $component->call('getSelectedTokenProperty'))->toThrow(MethodNotFoundException::class)
        ->and(fn () => $component->call('selectedToken'))->toThrow(MethodNotFoundException::class);
});
