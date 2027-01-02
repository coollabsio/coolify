<?php

use App\Models\PrivateKey;
use App\Models\Team;
use phpseclib3\Crypt\DSA;
use phpseclib3\Crypt\EC;
use phpseclib3\Crypt\RSA;

return static function (object $f, Closure $get): void {
    // Team zero owns the key of the Coolify host, and each team gets its own keys.
    $save = static fn (int $team, string $name, string $key) => PrivateKey::withoutEvents(fn () => PrivateKey::forceCreate([
        'uuid' => new_public_id(), 'team_id' => $team, 'name' => $name, 'private_key' => $key,
        'fingerprint' => PrivateKey::generateFingerprint($key),
    ]));
    $rsa = RSA::createKey(2048);
    $dsa = DSA::createKey(1024, 160);
    // Coolify reads only the public part of a post-quantum key, so any key data works.
    $string = static fn (string $value): string => pack('N', strlen($value)).$value;
    $quantum = "openssh-key-v1\0".$string('none').$string('none').$string('').pack('N', 1)
        .$string($string('ssh-mldsa44-ed25519').$string(random_bytes(1344))).$string(random_bytes(64));
    $keys = [
        'rsa' => $rsa->toString('PKCS1'),
        'rsa pkcs8' => RSA::createKey(3072)->toString('PKCS8'),
        'rsa openssh' => $rsa->toString('OpenSSH'),
        'ec' => EC::createKey('nistp256')->toString('PKCS8'),
        'ec sec1' => EC::createKey('nistp521')->toString('PKCS1'),
        'ec openssh' => EC::createKey('nistp384')->toString('OpenSSH'),
        'ed25519' => EC::createKey('Ed25519')->toString('OpenSSH'),
        'ed25519 pkcs8' => EC::createKey('Ed25519')->toString('PKCS8'),
        'ed25519 crlf' => str_replace("\n", "\r\n", EC::createKey('Ed25519')->toString('OpenSSH')),
        'quantum' => "-----BEGIN OPENSSH PRIVATE KEY-----\n".chunk_split(base64_encode($quantum), 70, "\n").'-----END OPENSSH PRIVATE KEY-----',
        'dsa' => $dsa->toString('PKCS1'),
        'dsa pkcs8' => $dsa->toString('PKCS8'),
        'dsa openssh' => $dsa->toString('OpenSSH'),
        'locked' => EC::createKey('Ed25519')->withPassword('sample')->toString('OpenSSH'),
        'locked pem' => $rsa->withPassword('sample')->toString('PKCS1'),
        'public' => $rsa->getPublicKey()->toString('PKCS8'),
        'text' => 'not a key',
    ];
    $saved = [];
    foreach ($keys as $name => $key) {
        $saved[$name] = $save($f->team->id, $name, $key);
    }
    $path = '/api/v1/security/keys';
    foreach ([$path, "$path/{$saved['rsa']->uuid}"] as $url) {
        $get($url, 401, 'anonymous');
        $get($url, 403, 'deploy');
        $get($url, 403, 'write');
        $get($url, 403, 'project');
        $get($url, 403, 'server');
    }
    $get($path, 200, 'foreign')->assertJsonCount(0);
    $get($path, 200)->assertJsonCount(count($keys))->assertJsonMissingPath('0.private_key')
        ->assertJsonPath('0.is_weak', true)->assertJsonPath('0.key_bits', 2048);
    $get($path, 200, 'member')->assertJsonMissingPath('0.private_key');
    $get($path, 200, 'sensitive')->assertJsonStructure([['private_key']]);
    $get($path, 200, 'root')->assertJsonStructure([['private_key']]);
    foreach ($saved as $name => $key) {
        $public = $get("$path/{$key->uuid}", 200)->assertJsonMissingPath('private_key')->json('public_key');
        $broken = in_array($name, ['locked', 'locked pem', 'public', 'text'], true);
        expect($public === 'Error loading private key')->toBe($broken, $name);
    }
    $get("$path/{$saved['ed25519']->uuid}", 200, 'sensitive')->assertJsonPath('key_type', 'ed25519');
    $get("$path/{$saved['ed25519']->uuid}", 404, 'foreign');
    $get("$path/missing", 404);

    $host = $save(0, 'host', $keys['ed25519']);
    $get("$path/{$host->uuid}", 200, 'instance')->assertJsonMissingPath('private_key');
    $get("$path/{$host->uuid}", 200, 'instanceSensitive')->assertJsonStructure(['private_key']);
    $get("$path/{$host->uuid}", 404, 'root');
    $root = Team::findOrFail(0);
    $admins = $root->members()->pluck('users.id')->all();
    $root->members()->updateExistingPivot($admins, ['role' => 'member']);
    try {
        $get("$path/{$host->uuid}", 403, 'instance');
        $get($path, 200, 'instance')->assertJsonPath('0.uuid', $host->uuid);
    } finally {
        $root->members()->updateExistingPivot($admins, ['role' => 'admin']);
    }
};
