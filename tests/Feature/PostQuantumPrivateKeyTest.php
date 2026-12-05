<?php

use App\Actions\Server\AuthorizedKeys;
use App\Livewire\Security\PrivateKey\Index;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Storage;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    Storage::fake('ssh-keys');

    $this->team = Team::factory()->create();
    $user = User::factory()->create();
    $this->team->members()->attach($user, ['role' => 'owner']);
    $this->actingAs($user);
    session(['currentTeam' => $this->team]);
});

it('stores an ML-DSA key with its public key and fingerprint', function () {
    $key = PrivateKey::createAndStore(['name' => 'ml-dsa', 'private_key' => fakeMldsaPrivateKey(), 'team_id' => $this->team->id])->fresh();

    expect($key->isPostQuantum())->toBeTrue()
        ->and($key->public_key)->toStartWith('ssh-mldsa44-ed25519 ')
        ->and($key->fingerprint)->toBe(AuthorizedKeys::fingerprint($key->public_key))
        ->and(PrivateKey::factory()->create(['team_id' => $this->team->id])->isPostQuantum())->toBeFalse();
});

it('generates an ML-DSA key with ssh-keygen', function () {
    Process::fake(function (PendingProcess $process) {
        $path = $process->command[array_search('-f', $process->command, true) + 1];
        file_put_contents($path, fakeMldsaPrivateKey());
        file_put_contents("{$path}.pub", 'ssh-mldsa44-ed25519 AAAA');

        return Process::result();
    });

    Livewire::test(Index::class)
        ->call('generatePrivateKey', 'mldsa44-ed25519')
        ->assertDispatched('success');

    expect(PrivateKey::query()->where('team_id', $this->team->id)->sole()->isPostQuantum())->toBeTrue();
});
