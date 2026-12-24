<?php

use App\Jobs\RemoveRotatedAuthorizedKeyJob;
use App\Jobs\RotatePrivateKeyJob;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use phpseclib3\Crypt\EC;

/*
 * Moves the servers of key 1 to key 2, and removes the old key later. Key 3 has the key data of key 1 in another team.
 */
$state = 'private-key-rotation:key-old';
$body = fn (): string => PrivateKey::find(1)->publicKeyBody();
// PHP closes the connection of the first server again after each other one, because $newKey->servers is loaded once. Go
// closes the connection of each moved server, so only the first call for each one counts here.
$once = function (array $result): array {
    $result['outside']['ssh'] = array_values(array_unique($result['outside']['ssh'], SORT_REGULAR));

    return $result;
};
$rotate = fn (?Closure $before = null, array $more = []): array => $more + ['job' => RotatePrivateKeyJob::class, 'args' => ['oldPrivateKeyId' => 1, 'newPrivateKeyId' => 2, 'startedByUserId' => 7], 'outcome' => 'done', 'cache' => [$state], 'before' => $before, 'normalize' => $once];
// The factory key, so the arguments do not depend on the database.
$oldBody = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFuGmoeGq/pojrsyP1pszcNVuZx9iFkCELtxrh31QJ68';
$pending = fn (string $server = 'server-1', string $status = 'moved_old_pending') => Cache::put($state, ['status' => 'finished', 'new_private_key_id' => 2, 'servers' => [
    $server => ['name' => 'Säver', 'status' => $status, 'message' => 'Moved'], '5' => ['name' => 'numeric', 'status' => 'failed', 'message' => 'x'],
]], 86400);
$remove = fn (?Closure $before = null, array $more = [], array $args = []): array => $more + ['job' => RemoveRotatedAuthorizedKeyJob::class, 'args' => $args + ['serverId' => 1, 'oldPrivateKeyId' => 1, 'oldPrivateKeyUuid' => 'key-old', 'oldPublicKeyBody' => $oldBody], 'outcome' => 'done', 'cache' => [$state],
    'before' => function () use ($before, $pending) {
        // Server 3 can be another record of the same host, so it does not use the old key here.
        DB::table('servers')->update(['private_key_id' => 2]);
        $pending();
        $before && $before();
    }];
$set = fn (int $server, array $values): Closure => fn () => DB::table('servers')->where('id', $server)->update($values);
$settings = fn (int $server, array $values): Closure => fn () => DB::table('server_settings')->where('server_id', $server)->update($values);
$statuses = fn (array $expected): Closure => fn (array $result) => expect(array_map(fn (array $row): string => $row['status'], $result['cache'][$state][0]['servers']))->toBe($expected);
$row = fn (string $status, string $message): Closure => fn (array $result) => expect($result['cache'][$state][0]['servers']['server-1'])->toMatchArray(['status' => $status, 'message' => $message]);
$quantum = function (): string {
    $public = pack('N', 19).'ssh-mldsa44-ed25519'.pack('N', 40).str_repeat('q', 40);
    $data = "openssh-key-v1\0\0\0\0\4none\0\0\0\4none\0\0\0\0\0\0\0\1".pack('N', strlen($public)).$public.str_repeat("\0", 200);

    return "-----BEGIN OPENSSH PRIVATE KEY-----\n".chunk_split(base64_encode($data), 70, "\n").'-----END OPENSSH PRIVATE KEY-----';
};
$useQuantum = fn () => DB::table('private_keys')->where('id', 2)->update(['private_key' => encrypt($quantum(), false), 'fingerprint' => 'quantum']);
$both = fn (string $status): array => ['server-1' => $status, 'server-2' => $status];
$hostKey = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI';

return [
    // These jobs must change nothing.
    'idle' => [
        'does nothing without the old key',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.example.com']);
        Team::factory()->create(['id' => 0]);
        Team::factory()->create(['id' => 1]);
        $key = fn (int $id, string $uuid, int $team, string $private) => PrivateKey::withoutEvents(fn () => PrivateKey::forceCreate(['id' => $id, 'uuid' => $uuid, 'name' => "Key ü $id", 'team_id' => $team, 'private_key' => $private, 'fingerprint' => PrivateKey::generateFingerprint($private)]));
        $old = PrivateKey::factory()->make(['team_id' => 0])->private_key;
        $key(1, 'key-old', 0, $old);
        $key(2, 'key-new', 0, EC::createKey('Ed25519')->toString('OpenSSH'));
        $key(3, 'key-twin', 1, $old);
        foreach ([1 => ['root', 0, 1], 2 => ['deployer', 0, 1], 3 => ['root', 1, 3]] as $id => [$user, $team, $private]) {
            $server = Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'name' => "Säver $id", 'team_id' => $team, 'private_key_id' => $private, 'ip' => "10.0.0.$id", 'user' => $user]);
            $server->settings->update(['is_reachable' => true, 'is_usable' => true]);
        }
    },

    'cases' => [
        'moves the servers after the new key works' => $rotate(null, ['check' => function (array $result) use ($statuses, $both) {
            $statuses($both('moved_old_pending'))($result);
            expect($result['queued'])->toHaveCount(2)
                ->and($result['rows']['servers']['changed'][1]['private_key_id'])->toBe([1, 2])
                ->and($result['rows']['servers']['changed'])->not->toHaveKey(3)
                ->and(json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES))->toContain('cpk:', ':key-new', 'deployer@10.0.0.2');
        }]),
        'waits for the longest deployment before it removes the old key' => $rotate($settings(1, ['dynamic_timeout' => 90000]), ['check' => fn (array $result) => expect($result['cache'][$state][0]['servers']['server-1']['message'])->toContain('in 1 day 1 hour,')]),
        'keeps a server on the old key when the new one cannot log in' => $rotate($settings(1, ['is_reachable' => false]), ['ssh' => [['match' => 'ls /', 'exit_code' => 255, 'stderr' => 'deployer@10.0.0.2: Permission denied (publickey).']],
            'check' => function (array $result) use ($statuses, $both) {
                $statuses($both('failed'))($result);
                expect($result['queued'])->toBe([])->and($result['rows'])->not->toHaveKey('servers')
                    ->and(json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES))->toContain('$tmp.lines');
            }]),
        'keeps the new key when another server of the host uses it' => $rotate(fn () => DB::table('servers')->where('id', 3)->update(['private_key_id' => 2, 'ip' => '10.0.0.1']), ['ssh' => [['match' => 'ls /', 'exit_code' => 255]], 'check' => $statuses($both('failed'))]),
        'ignores a failure to undo the change' => $rotate(null, ['ssh' => [['match' => 'ls /', 'exit_code' => 255], ['match' => 'tmp.lines" --', 'exit_code' => 1, 'stderr' => 'read-only']], 'check' => $statuses($both('failed'))]),
        'reports why it cannot add the new key' => $rotate(null, ['ssh' => [
            ['match' => 'awk -v', 'host' => '10.0.0.1', 'exit_code' => 3, 'stderr' => 'The old key is not in ~/.ssh/authorized_keys of the SSH user.'],
            ['match' => 'awk -v', 'host' => '10.0.0.2', 'exit_code' => 255, 'stderr' => 'ssh: connect to host 10.0.0.2 port 22: Connection refused'],
        ], 'check' => $statuses(['server-1' => 'old_key_not_found', 'server-2' => 'unreachable'])]),
        'removes the address from other errors' => $rotate(null, ['ssh' => [['match' => 'awk -v', 'host' => '10.0.0.1', 'exit_code' => 1, 'stderr' => 'Cannot create the lock file on 10.0.0.1: token=abc']],
            'check' => fn (array $result) => expect($result['cache'][$state][0]['servers']['server-1']['message'])->toContain('Could not add the new key:', 'the server')->not->toContain('10.0.0.1')]),
        'skips servers without commands' => $rotate(function () use ($set, $settings) {
            $set(1, ['server_metadata' => '{"transfer":{"status":"transferred"}}'])();
            $settings(2, ['force_disabled' => true])();
        }, ['check' => $statuses(['server-1' => 'skipped', 'server-2' => 'unreachable'])]),
        'needs a current OpenSSH for a post quantum key' => $rotate(function () use ($useQuantum, $set) {
            $useQuantum();
            $set(1, ['server_metadata' => '{"ssh_server_software":"OpenSSH_9.6p1 Ubuntu-3"}'])();
            $set(2, ['server_metadata' => '{"ssh_server_software":"OpenSSH_10.6"}'])();
        }, ['check' => $statuses(['server-1' => 'unsupported', 'server-2' => 'moved_old_pending'])]),
        'tries a post quantum key on an unknown server' => $rotate($useQuantum, ['check' => $statuses($both('moved_old_pending'))]),
        'fails without the new key' => $rotate(function () use ($state) {
            Cache::put($state, ['started_at' => 5, 'float' => 1.5, 'status' => 'queued'], 100);
            DB::table('private_keys')->where('id', 2)->update(['team_id' => 1]);
        }, ['check' => fn (array $result) => expect($result['cache'][$state][0])->toEqual(['started_at' => 5, 'float' => 1.5, 'status' => 'failed', 'error' => 'The new key does not exist anymore.'])]),
        'does nothing without the old key' => $rotate(null, ['args' => ['oldPrivateKeyId' => 99, 'newPrivateKeyId' => 2], 'check' => fn (array $result) => expect($result['rows'])->toBe([])]),
        'rotates a key without servers' => $rotate(fn () => DB::table('servers')->update(['private_key_id' => 2]), ['check' => fn (array $result) => expect($result['cache'][$state][0]['servers'])->toBe([])->and($result['outside']['ssh'])->toBe([])]),

        'removes the old key' => $remove(null, ['check' => $row('moved', 'Moved to the new key. The old key was removed.')]),
        'removes the old key without root' => $remove(fn () => $pending('server-2'), ['check' => fn (array $result) => expect($result['cache'][$state][0]['servers']['server-2']['status'])->toBe('moved')], ['serverId' => 2]),
        'does not change the result of a newer rotation' => $remove(fn () => $pending(status: 'failed'), ['check' => $row('failed', 'Moved')]),
        'removes the old key after the result expired' => $remove(fn () => Cache::forget($state), ['check' => fn (array $result) => expect($result['cache'][$state][0])->toBeNull()->and(json_encode($result['outside']['ssh']))->toContain('grep -vF')]),
        'keeps the old key when the server uses it again' => $remove($set(1, ['private_key_id' => 1]), ['check' => $row('moved_old_not_removed', 'The old key stays on the server, because the server uses it again.')]),
        'keeps the old key when the server has another record of it' => $remove($set(1, ['private_key_id' => 3]), ['check' => $row('moved_old_not_removed', 'The old key stays on the server, because the server uses it again.')]),
        'keeps the old key of a disabled server' => $remove($settings(1, ['force_disabled' => true]), ['check' => $row('moved_old_not_removed', 'The old key stays on the server, because Coolify does not run commands on it.')]),
        'keeps the old key when another team uses it on the host' => $remove($set(3, ['ip' => '10.0.0.1', 'private_key_id' => 3]), ['check' => $row('moved_old_not_removed', 'The old key stays on the server, because another server for this host uses it.')]),
        'keeps the old key when the other record can be the same host' => $remove(function () {
            DB::table('servers')->where('id', 3)->update(['private_key_id' => 3]);
            DB::table('server_settings')->where('server_id', 1)->update(['ssh_host_key' => null]);
            DB::table('server_settings')->where('server_id', 3)->update(['ssh_host_key' => null]);
        }, ['check' => $row('moved_old_not_removed', 'The old key stays on the server, because another server for this host uses it.')]),
        'removes the old key when the other record is another host' => $remove(function () use ($hostKey) {
            DB::table('servers')->where('id', 3)->update(['private_key_id' => 3]);
            DB::table('server_settings')->where('server_id', 1)->update(['ssh_host_key' => "{$hostKey}A one"]);
            DB::table('server_settings')->where('server_id', 3)->update(['ssh_host_key' => "{$hostKey}B two"]);
        }, ['check' => $row('moved', 'Moved to the new key. The old key was removed.')]),
        'does nothing for a deleted server' => $remove($set(1, ['deleted_at' => '2026-03-01 00:00:00']), ['check' => fn (array $result) => expect($result['rows'])->toBe([])->and($result['outside']['ssh'])->toBe([])]),
        'tries a removal that failed again' => $remove(null, ['outcome' => 'retried', 'ssh' => [['match' => 'grep -vF', 'exit_code' => 1, 'stderr' => 'Another authorized_keys edit is running on 10.0.0.1; try again later.']],
            'check' => $row('moved_old_pending', 'Moved')]),
    ],
];
