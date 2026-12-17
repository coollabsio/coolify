<?php

use App\Livewire\Project\Application\Source;
use App\Livewire\Project\New\GithubPrivateRepositoryDeployKey;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Str;
use Livewire\Livewire;

uses(RefreshDatabase::class);

/**
 * A deployment copies the deploy key of an application to its server. The key that Coolify uses to log in to
 * its own host stays with the admins of its team, also for members with write on the whole team. Members
 * without write on the whole team keep only the key that the application already uses.
 */
beforeEach(function () {
    Storage::fake('ssh-keys');
    Server::flushIdentityMap();
    InstanceSettings::query()->forceCreate(['id' => 0, 'is_api_enabled' => true]);

    $this->rootTeam = Team::factory()->create(['id' => 0]);
    $this->admin = User::factory()->create();
    $this->member = User::factory()->create();
    $this->rootTeam->members()->attach($this->admin, ['role' => 'admin']);
    $this->rootTeam->members()->attach($this->member, [
        'role' => 'member',
        'access' => json_encode([['scope' => 'team', 'uuid' => null, 'levels' => ['write']]]),
    ]);

    // The factory gives every key the same text, so the keys are created without the duplicate check.
    $createKey = fn (array $attributes) => PrivateKey::withoutEvents(
        fn () => PrivateKey::factory()->create(['uuid' => (string) Str::uuid(), 'team_id' => 0, ...$attributes])
    );
    $this->hostKey = $createKey(['id' => 0, 'name' => 'host key']);
    $this->remoteKey = $createKey(['name' => 'remote server key']);
    $this->deployKey = $createKey(['name' => 'deploy key', 'is_git_related' => true]);
    $this->otherDeployKey = $createKey(['name' => 'other deploy key', 'is_git_related' => true]);

    $this->localhost = Server::factory()->create(['id' => 0, 'team_id' => 0, 'ip' => 'host.docker.internal', 'private_key_id' => 0]);
    $this->remote = Server::factory()->create(['team_id' => 0, 'ip' => '203.0.113.9', 'private_key_id' => $this->remoteKey->id]);
    $this->destination = $this->remote->standaloneDockers()->firstOrFail();

    $this->project = Project::factory()->create(['team_id' => 0]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
    $this->application = Application::factory()->create([
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'git_repository' => 'git@git.example.com:acme/web.git',
        'git_branch' => 'main',
        'source_id' => null,
        'source_type' => null,
        'private_key_id' => $this->deployKey->id,
    ]);
});

afterEach(function () {
    Server::flushIdentityMap();
});

function deployKeySelectionActAs(User $user): void
{
    test()->actingAs($user);
    session(['currentTeam' => test()->rootTeam]);
}

function deployKeySelectionApiPayload(PrivateKey $privateKey): array
{
    return [
        'project_uuid' => test()->project->uuid,
        'environment_uuid' => test()->environment->uuid,
        'server_uuid' => test()->remote->uuid,
        'private_key_uuid' => $privateKey->uuid,
        'git_repository' => 'git@git.example.com:acme/web.git',
        'git_branch' => 'main',
        'build_pack' => 'dockerfile',
        'ports_exposes' => '3000',
        'autogenerate_domain' => false,
    ];
}

test('member with write on the whole team cannot set the key of the Coolify host as deploy key', function () {
    deployKeySelectionActAs($this->member);

    $component = Livewire::test(Source::class, ['application' => $this->application]);
    expect($component->get('privateKeys')->pluck('id')->all())
        ->toContain($this->otherDeployKey->id)
        ->not->toContain($this->hostKey->id);

    $component->call('setPrivateKey', $this->hostKey->id);

    expect($this->application->fresh()->private_key_id)->toBe($this->deployKey->id);
});

test('member with write on the whole team can set another team key as deploy key', function () {
    deployKeySelectionActAs($this->member);

    Livewire::test(Source::class, ['application' => $this->application])
        ->call('setPrivateKey', $this->otherDeployKey->id);

    expect($this->application->fresh()->private_key_id)->toBe($this->otherDeployKey->id);
});

test('admin can set the key of the Coolify host as deploy key', function () {
    deployKeySelectionActAs($this->admin);

    Livewire::test(Source::class, ['application' => $this->application])
        ->call('setPrivateKey', $this->hostKey->id);

    expect($this->application->fresh()->private_key_id)->toBe($this->hostKey->id);
});

test('member cannot set the key that the Coolify host uses after a key change', function () {
    $this->localhost->update(['private_key_id' => $this->remoteKey->id]);
    deployKeySelectionActAs($this->member);

    Livewire::test(Source::class, ['application' => $this->application])
        ->call('setPrivateKey', $this->remoteKey->id);

    expect($this->application->fresh()->private_key_id)->toBe($this->deployKey->id);
});

test('member cannot create a deploy key application with the key of the Coolify host', function () {
    deployKeySelectionActAs($this->member);
    $component = fn () => Livewire::test(GithubPrivateRepositoryDeployKey::class, ['type' => 'private-deploy-key'])
        ->set('parameters', ['project_uuid' => $this->project->uuid, 'environment_uuid' => $this->environment->uuid])
        ->set('query', ['destination' => $this->destination->uuid]);

    $component()->call('setPrivateKey', $this->hostKey->id)->assertForbidden();

    $component()
        ->set('private_key_id', $this->hostKey->id)
        ->set('repository_url', 'git@git.example.com:acme/web.git')
        ->set('branch', 'main')
        ->call('submit');

    expect(Application::query()->where('private_key_id', $this->hostKey->id)->exists())->toBeFalse();

    $component()
        ->call('setPrivateKey', $this->otherDeployKey->id)
        ->set('repository_url', 'git@git.example.com:acme/web.git')
        ->set('branch', 'main')
        ->call('submit');

    expect(Application::query()->where('private_key_id', $this->otherDeployKey->id)->count())->toBe(1);
});

test('new deploy key application page does not offer the key that the Coolify host uses to a member', function () {
    $this->localhost->update(['private_key_id' => $this->remoteKey->id]);
    deployKeySelectionActAs($this->member);

    $offered = Livewire::test(GithubPrivateRepositoryDeployKey::class, ['type' => 'private-deploy-key'])
        ->get('private_keys')->pluck('id')->all();

    expect($offered)->toContain($this->otherDeployKey->id)
        ->not->toContain($this->remoteKey->id)
        ->not->toContain($this->hostKey->id);
});

test('private deploy key api refuses the key of the Coolify host to a member', function () {
    $token = $this->member->createToken('member', ['read', 'write'], null, 0)->plainTextToken;

    $this->withToken($token)
        ->postJson('/api/v1/applications/private-deploy-key', deployKeySelectionApiPayload($this->hostKey))
        ->assertForbidden();

    expect(Application::query()->where('private_key_id', $this->hostKey->id)->exists())->toBeFalse();

    $this->withToken($token)
        ->postJson('/api/v1/applications/private-deploy-key', deployKeySelectionApiPayload($this->otherDeployKey))
        ->assertCreated();
});

test('saving a source page that was opened before a key change keeps the new deploy key', function () {
    $resourceWriter = User::factory()->create();
    $this->rootTeam->members()->attach($resourceWriter, ['role' => 'member', 'access' => json_encode([
        ['scope' => 'resource', 'uuid' => $this->application->uuid, 'levels' => ['read', 'write']],
    ])]);

    deployKeySelectionActAs($resourceWriter);
    $pageOpenedEarlier = Livewire::test(Source::class, ['application' => $this->application->fresh()])
        ->assertSet('privateKeyId', $this->deployKey->id);

    deployKeySelectionActAs($this->admin);
    Livewire::test(Source::class, ['application' => $this->application->fresh()])
        ->call('setPrivateKey', $this->otherDeployKey->id);

    deployKeySelectionActAs($resourceWriter);
    $pageOpenedEarlier->set('gitBranch', 'other-branch')->call('submit');

    expect($this->application->fresh())
        ->git_branch->toBe('other-branch')
        ->private_key_id->toBe($this->otherDeployKey->id);
});

test('member cannot scan a repository with the key of the Coolify host', function () {
    deployKeySelectionActAs($this->member);

    $this->postJson("/project/{$this->project->uuid}/environment/{$this->environment->uuid}/new/scan", [
        'flow' => 'private-deploy-key',
        'repository_url' => 'git@git.example.com:acme/web.git',
        'git_branch' => 'main',
        'private_key_id' => $this->hostKey->id,
    ])->assertForbidden();

    Livewire::test(GithubPrivateRepositoryDeployKey::class, ['type' => 'private-deploy-key'])
        ->set('parameters', ['project_uuid' => $this->project->uuid, 'environment_uuid' => $this->environment->uuid])
        ->set('query', ['destination' => $this->destination->uuid])
        ->set('private_key_id', $this->hostKey->id)
        ->set('repository_url', 'git@git.example.com:acme/web.git')
        ->set('branch', 'main')
        ->call('detectRepository')
        ->assertDispatched('error', fn (string $event, array $params): bool => str_contains((string) ($params[0] ?? ''), 'Only an admin can use the private key'));
});
