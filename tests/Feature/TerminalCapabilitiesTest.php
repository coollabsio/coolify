<?php

use App\Actions\Terminal\IssueTerminalSession;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Storage;
use phpseclib3\Crypt\EC;

uses(RefreshDatabase::class);

it('probes container capabilities with exactly one elevation layer', function (string $user, string $sudo) {
    config()->set('app.key', 'base64:'.base64_encode(random_bytes(32)));
    config()->set('constants.ssh.mux_enabled', false);
    Storage::fake('ssh-keys');
    $team = Team::factory()->create();
    $key = PrivateKey::create([
        'name' => 'Terminal test key',
        'private_key' => EC::createKey('Ed25519')->toString('OpenSSH'),
        'team_id' => $team->id,
    ]);
    $server = Server::factory()->create([
        'user' => $user,
        'team_id' => $team->id,
        'private_key_id' => $key->id,
    ]);
    $server->settings->update(['is_reachable' => true, 'is_usable' => true, 'is_terminal_enabled' => true]);
    $owner = User::factory()->create();
    $owner->teams()->attach($team, ['role' => 'owner']);
    test()->actingAs($owner);
    session(['currentTeam' => $team]);
    Process::fake(function ($process) {
        $script = remoteProcessScript($process);
        if (str_contains($script, 'docker inspect') && ! str_contains($script, '.Config.OpenStdin')) {
            return Process::result(output: json_encode(['State' => ['Status' => 'running']]));
        }

        return Process::result(output: 'true');
    });

    $result = IssueTerminalSession::run($owner, true, 'game-1', $server->uuid, 'attach', '127.0.0.1', null);
    expect($result['attachAvailable'])->toBeTrue()
        ->and($result['hasShell'])->toBeTrue()
        ->and($result['mode'])->toBe('attach');

    Process::assertRan(function ($process) use ($sudo) {
        if (! str_contains(remoteProcessScript($process), '.Config.OpenStdin')) {
            return false;
        }
        expect(remoteProcessScript($process))
            ->toContain("\n{$sudo}docker inspect --format '{{.Config.OpenStdin}}' 'game-1' 2>/dev/null\n")
            ->not->toContain('sudo sudo');

        return true;
    });
    Process::assertRan(function ($process) use ($sudo) {
        if (! str_contains(remoteProcessScript($process), 'docker exec')) {
            return false;
        }
        expect(remoteProcessScript($process))
            ->toContain("{$sudo}docker exec 'game-1' bash -c 'exit 0' 2>/dev/null || {$sudo}docker exec 'game-1' sh -c 'exit 0' 2>/dev/null")
            ->not->toContain('sudo sudo');

        return true;
    });
})->with([
    'root' => ['root', ''],
    'non-root' => ['ubuntu', 'sudo '],
]);
