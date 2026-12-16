<?php

use App\Livewire\Source\Github\Change;
use App\Models\GithubApp;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Storage;
use Livewire\Livewire;

uses(RefreshDatabase::class);

function githubAppForeignKeyMaterial(): string
{
    $key = openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]);
    openssl_pkey_export($key, $privateKey);

    return $privateKey;
}

beforeEach(function () {
    Storage::fake('ssh-keys');
    InstanceSettings::forceCreate(['id' => 0]);
    Http::preventStrayRequests();

    $this->victimTeam = Team::factory()->create();
    $this->victimKey = PrivateKey::create(['name' => 'Victim Key', 'private_key' => githubAppForeignKeyMaterial(), 'team_id' => $this->victimTeam->id]);

    $this->attackerTeam = Team::factory()->create();
    $this->attacker = User::factory()->create();
    $this->attackerTeam->members()->attach($this->attacker->id, ['role' => 'owner']);
    $this->attackerApp = GithubApp::create([
        'name' => 'Own GitHub App',
        'api_url' => 'https://api.github.com',
        'html_url' => 'https://github.com',
        'custom_user' => 'git',
        'custom_port' => 22,
        'team_id' => $this->attackerTeam->id,
        'is_system_wide' => false,
    ]);

    $this->actingAs($this->attacker);
    session(['currentTeam' => $this->attackerTeam]);
});

test('a rejected private key of another team is not deleted by a later delete in the same request', function () {
    Livewire::withQueryParams(['github_app_uuid' => $this->attackerApp->uuid])->test(Change::class)
        ->update(
            calls: [
                ['method' => 'updateGithubAppName', 'params' => [], 'path' => '', 'metadata' => []],
                ['method' => 'delete', 'params' => [], 'path' => '', 'metadata' => []],
            ],
            updates: ['privateKeyId' => $this->victimKey->id],
        );

    expect(GithubApp::query()->find($this->attackerApp->id))->toBeNull()
        ->and(PrivateKey::query()->find($this->victimKey->id))->not->toBeNull();
});

test('a rejected private key of another team is not saved by a later call in the same request', function () {
    Livewire::withQueryParams(['github_app_uuid' => $this->attackerApp->uuid])->test(Change::class)
        ->update(
            calls: [
                ['method' => 'updateGithubAppName', 'params' => [], 'path' => '', 'metadata' => []],
                ['method' => 'createGithubAppManually', 'params' => [], 'path' => '', 'metadata' => []],
            ],
            updates: ['privateKeyId' => $this->victimKey->id],
        );

    expect($this->attackerApp->fresh()->private_key_id)->not->toBe($this->victimKey->id);
});

test('deleting a GitHub App with a stored private key of another team keeps that key', function () {
    $this->attackerApp->forceFill(['private_key_id' => $this->victimKey->id])->save();

    $this->attackerApp->fresh()->delete();

    expect(PrivateKey::query()->find($this->victimKey->id))->not->toBeNull();
});

test('deleting a GitHub App keeps its private key when a backup storage of the team uses it', function () {
    $sharedKey = PrivateKey::create(['name' => 'Shared Key', 'private_key' => githubAppForeignKeyMaterial(), 'team_id' => $this->attackerTeam->id]);
    S3Storage::withoutEvents(fn () => S3Storage::forceCreate([
        'uuid' => 'sftp-storage-uuid',
        'name' => 'sftp',
        'type' => 'sftp',
        'endpoint' => 'sftp://backup.example.com:22/backups',
        'key' => 'backup',
        'secret' => '',
        'bucket' => 'backups',
        'region' => 'us-east-1',
        'private_key_id' => $sharedKey->id,
        'team_id' => $this->attackerTeam->id,
    ]));
    $this->attackerApp->forceFill(['private_key_id' => $sharedKey->id])->save();

    $this->attackerApp->fresh()->delete();

    expect(PrivateKey::query()->find($sharedKey->id))->not->toBeNull();
});
