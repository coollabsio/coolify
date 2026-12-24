<?php

use App\Models\GithubApp;
use App\Models\PrivateKey;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Storage;
use phpseclib3\Crypt\DSA;
use phpseclib3\Crypt\EC;
use phpseclib3\Crypt\RSA;
use Tests\Support\LaravelGoWrites\Support\Calls;

return [
    'fixtures' => function (object $f): void {
        $string = fn (string $value): string => pack('N', strlen($value)).$value;
        $quantum = "openssh-key-v1\0".$string('none').$string('none').$string('').pack('N', 1).$string($string('ssh-mldsa44-ed25519').$string(random_bytes(1344))).$string(random_bytes(64));
        $rsa = RSA::createKey(2048);
        $ed = EC::createKey('Ed25519')->toString('OpenSSH');
        $putty = EC::createKey('Ed25519');
        $f->good = [
            'ed25519' => $ed,
            'ed25519 pkcs8' => EC::createKey('Ed25519')->toString('PKCS8'),
            'crlf' => "\r\n ".str_replace("\n", "\r\n", EC::createKey('Ed25519')->toString('OpenSSH')),
            'rsa' => $rsa->toString('PKCS1'),
            'rsa pkcs8' => RSA::createKey(3072)->toString('PKCS8'),
            'rsa openssh' => RSA::createKey(2048)->toString('OpenSSH'),
            'ec' => EC::createKey('nistp256')->toString('PKCS8'),
            'ec sec1' => EC::createKey('nistp521')->toString('PKCS1'),
            'ec openssh' => EC::createKey('nistp384')->toString('OpenSSH'),
            'quantum' => "-----BEGIN OPENSSH PRIVATE KEY-----\n".chunk_split(base64_encode($quantum), 70, "\n").'-----END OPENSSH PRIVATE KEY-----',
        ];
        $f->base64 = base64_encode(EC::createKey('Ed25519')->toString('OpenSSH'));
        $f->bad = [
            'text' => 'not a key', 'base64 text' => base64_encode('still not a key'), 'zero' => '0', 'pem without data' => "-----BEGIN OPENSSH PRIVATE KEY-----\n-----END OPENSSH PRIVATE KEY-----",
            'cut' => substr($ed, 0, 120), 'public' => $rsa->getPublicKey()->toString('PKCS8'), 'openssh public' => $rsa->getPublicKey()->toString('OpenSSH'),
            'ssh2 public' => "---- BEGIN SSH2 PUBLIC KEY ----\nAAAA\n---- END SSH2 PUBLIC KEY ----", 'locked' => $putty->withPassword('x')->toString('OpenSSH'), 'locked pem' => $rsa->withPassword('x')->toString('PKCS1'),
            'locked pkcs8' => $rsa->withPassword('x')->toString('PKCS8'), 'small' => RSA::createKey(1024)->toString('PKCS1'), 'small openssh' => RSA::createKey(1024)->toString('OpenSSH'),
            'dsa' => ($dsa = DSA::createKey(1024, 160))->toString('PKCS1'), 'dsa pkcs8' => $dsa->toString('PKCS8'), 'dsa openssh' => $dsa->toString('OpenSSH'),
            'secp256k1' => EC::createKey('secp256k1')->toString('PKCS8'), 'secp256k1 sec1' => EC::createKey('secp256k1')->toString('PKCS1'), 'nistp224' => EC::createKey('nistp224')->toString('PKCS8'), 'brainpool' => EC::createKey('brainpoolP256r1')->toString('PKCS8'),
            'ed448' => EC::createKey('Ed448')->toString('PKCS8'), 'putty' => $putty->toString('PuTTY'), 'locked putty' => $putty->withPassword('x')->toString('PuTTY'),
            'der' => preg_replace('/-----[^-]+-----|\s+/', '', $rsa->toString('PKCS1')), 'der pkcs8' => preg_replace('/-----[^-]+-----|\s+/', '', $rsa->toString('PKCS8')),
            'one line' => str_replace("\n", ' ', $ed),
        ];
        $key = fn (int $team, string $uuid, string $private) => PrivateKey::withoutEvents(fn () => PrivateKey::forceCreate(['uuid' => $uuid, 'name' => $uuid, 'team_id' => $team, 'private_key' => $private, 'fingerprint' => PrivateKey::generateFingerprint($private)]))->id;
        $f->renamed = EC::createKey('Ed25519')->toString('OpenSSH');
        $f->key = $key($f->team->id, 'store-key', $f->renamed);
        $key($f->team->id, 'store-dsa', $f->bad['dsa']);
        $f->used = $key($f->team->id, 'store-used', EC::createKey('Ed25519')->toString('OpenSSH'));
        $key($f->team->id, 'store-broken', "broken\r\ntext");
        $f->foreign = EC::createKey('Ed25519')->toString('OpenSSH');
        $key($f->other->team->id, 'other-key', $f->foreign);
        $key(0, 'root-key', EC::createKey('Ed25519')->toString('OpenSSH'));
    },
    'run' => function (object $f, Calls $call): void {
        $call->watchCache("team:{$f->team->id}:has-weak-private-keys", 'team:0:has-weak-private-keys');
        $path = '/api/v1/security/keys';
        $stored = function (string $uuid, string $private): void {
            $file = Storage::disk('ssh-keys')->path("ssh_key@$uuid");
            expect(is_file($file) ? file_get_contents($file) : null)->toBe($private)->and(fileperms($file) & 0777)->toBe(0600);
        };
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'scopedResource' => 403] as $role => $status) {
            $call('POST', $path, ['private_key' => $f->good['ed25519']], $status, $role);
            $call('PATCH', "$path/store-key", ['name' => 'xyz'], $status, $role);
        }
        $call('POST', $path, [], 400);
        foreach ([null, 5, ['a' => 1], '<script>', str_repeat('a', 300)] as $value) {
            $call('POST', $path, ['name' => $value, 'description' => $value, 'private_key' => is_string($value) ? null : $value], 422);
            $call('PATCH', "$path/store-key", ['name' => $value, 'description' => $value, 'private_key' => is_string($value) ? null : $value], 422);
        }
        $call('PATCH', "$path/store-key", ['name' => 'xyz', 'team_id' => 0, 'uuid' => 'store-dsa'], 422);
        foreach ($f->bad as $private) {
            $call('POST', $path, ['name' => 'bad', 'private_key' => $private], 422);
            $call('PATCH', "$path/store-key", ['private_key' => $private], 422);
        }
        $call->random(['name'], sameLength: false);
        $call('POST', $path, ['private_key' => $f->good['ed25519'], 'extra' => 1], 201, 'write');
        $call->random([]);
        foreach (array_slice($f->good, 1) as $name => $private) {
            $call('POST', $path, ['name' => "key $name", 'description' => 'key', 'private_key' => $private], 201);
            $call('POST', $path, ['name' => "key $name", 'private_key' => $private], 422);
        }
        $call('POST', $path, ['name' => 'packed', 'description' => ' ', 'private_key' => $f->base64], 201);
        $call('POST', $path, ['name' => 'packed', 'private_key' => rtrim($f->base64, '=')], 422);
        $call('POST', $path, ['name' => 'same as another team', 'private_key' => $f->foreign], 201);
        $call('POST', $path, ['name' => 'root', 'private_key' => $f->foreign], 201, 'instance');

        // Updates
        $call('PATCH', "$path/other-key", ['name' => 'xyz'], 404);
        $call('PATCH', "$path/store-key", ['name' => 'xyz'], 404, 'foreign');
        $call('PATCH', "$path/root-key", ['name' => 'Root'], 201, 'instance');
        $call('PATCH', "$path/store-key", ['name' => 'Renamed', 'description' => null], 201, 'write');
        $call('PATCH', "$path/store-key", ['description' => 'text'], 201);
        $call('PATCH', "$path/store-dsa", ['name' => 'Old'], 201);
        $call('PATCH', "$path/store-broken", ['name' => 'Broken'], 201);
        $call('PATCH', "$path/store-key", ['private_key' => str_replace("\n", "\r\n", $f->renamed)], 201);
        $call('PATCH', "$path/store-key", ['private_key' => $f->good['rsa']], 422);
        $f->server->forceFill(['private_key_id' => $f->key])->saveQuietly();
        $new = EC::createKey('Ed25519')->toString('OpenSSH');
        static $changed;
        $changed ??= $new;
        $call('PATCH', "$path/store-key", ['private_key' => $changed, 'name' => 'Changed'], 201);
        $stored('store-key', trim($changed)."\n");
        DB::table('servers')->where('id', $f->server->id)->update(['private_key_id' => $f->used]);

        // Deletes
        foreach (['anonymous' => 401, 'write' => 403, 'read' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'foreign' => 404] as $role => $status) {
            $call('DELETE', "$path/store-key", null, $status, $role);
        }
        $call('DELETE', "$path/store-used", null, 422);
        DB::table('servers')->where('id', $f->server->id)->update(['private_key_id' => $f->key, 'deleted_at' => now()]);
        $source = GithubApp::forceCreate(['uuid' => 'uses-key', 'name' => 'app', 'team_id' => $f->team->id, 'private_key_id' => $f->used, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'is_public' => false]);
        $call('DELETE', "$path/store-used", null, 422);
        GithubApp::query()->whereKey($source->id)->delete();
        $call('DELETE', "$path/store-used");
        $call('DELETE', "$path/store-key?uuid=store-dsa");
        $call('DELETE', "$path/store-key?uuid=", null, 422);
        // A server of another team can still use the key by its id.
        $call('DELETE', "$path/store-key", null, 422);
        DB::table('servers')->where('id', $f->other->server->id)->update(['private_key_id' => 99]);
        $call('DELETE', "$path/store-key");
        $call('DELETE', "$path/store-key", null, 404);
        $call('DELETE', "$path/store-broken");
        $call('DELETE', "$path/root-key", null, 200, 'instance');
    },
];
