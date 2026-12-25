<?php

use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Contracts\Encryption\DecryptException;
use Illuminate\Encryption\Encrypter;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Facade;

$old = str_repeat('o', 32);
$lost = str_repeat('l', 32);
$keys = function (array $previous) {
    config(['app.previous_keys' => array_map(fn (string $key): string => 'base64:'.base64_encode($key), $previous)]);
    app()->forgetInstance('encrypter');
    Facade::clearResolvedInstance('encrypter');
};
$rotated = [
    'env' => ['APP_PREVIOUS_KEYS' => 'base64:'.base64_encode($old)],
    // The command knows one old key. The comparison of the rows also reads the value that the command cannot decrypt.
    'config' => fn () => $keys([$old]), 'before' => fn () => $keys([$old, $lost]), 'after' => fn () => $keys([$old, $lost]),
];
$onlyNew = function (array $result): array {
    // The comparison of the rows decrypts, so it does not see the key of a value.
    $new = new Encrypter(Crypt::getKey(), config('app.cipher'));
    foreach ([['private_keys', 'private_key'], ['users', 'two_factor_secret'], ['gitlab_apps', 'webhook_token'], ['instance_settings', 'smtp_password'], ['server_settings', 'sentinel_token'], ['server_settings', 'geoip_maxmind_license_key']] as [$table, $column]) {
        foreach (DB::table($table)->whereNotNull($column)->orderBy('id')->pluck($column) as $value) {
            try {
                $new->decryptString($value);
                $result['keys'][$column][] = 'new';
            } catch (DecryptException) {
                $result['keys'][$column][] = 'old';
            }
        }
    }

    // The columns of a model have no order.
    sort($result['output']);

    return $result;
};

return [
    'seed' => function () use ($old, $lost, $keys) {
        $keys([$old, $lost]);
        $encrypt = fn (string $key, string $value): string => (new Encrypter($key, 'aes-256-cbc'))->encryptString($value);
        InstanceSettings::forceCreate(['id' => 0, 'smtp_password' => 'current']);
        Team::factory()->create(['id' => 0]);
        $user = User::factory()->create(['id' => 0]);
        DB::table('users')->update(['two_factor_secret' => (new Encrypter($old, 'aes-256-cbc'))->encrypt('SECRET')]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        DB::table('private_keys')->update(['private_key' => $encrypt($old, $key->private_key)]);
        GitlabApp::forceCreate(['id' => 3, 'uuid' => 'gitlab', 'name' => 'gitlab', 'team_id' => 0, 'api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com', 'webhook_token' => 'plain']);
        DB::table('gitlab_apps')->update(['webhook_token' => $encrypt($old, 'hook'), 'app_secret' => 'never encrypted']);
        foreach ([0, 1] as $id) {
            Server::factory()->create(['id' => $id, 'team_id' => 0, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->where('server_id', 0)->update(['is_reachable' => true, 'is_usable' => true, 'is_sentinel_enabled' => true,
            'sentinel_token' => $encrypt($old, (new Encrypter($old, 'aes-256-cbc'))->encrypt('token'))]);
        DB::table('server_settings')->where('server_id', 1)->update(['geoip_maxmind_license_key' => $encrypt($lost, 'lost')]);
    },
    'cases' => [
        'encrypts the values of an old key again' => $rotated + [
            'command' => 'app-key:reencrypt --force', 'exit' => 1, 'different' => $onlyNew,
            'check' => fn (array $result) => expect($result['keys'])->toEqual(['private_key' => ['new'], 'two_factor_secret' => ['new'], 'webhook_token' => ['new'], 'smtp_password' => ['new'], 'sentinel_token' => ['new', 'new'], 'geoip_maxmind_license_key' => ['old']])
                ->and(array_column($result['queued'], 'class'))->toContain('App\Actions\Server\StartSentinel'),
        ],
        'counts the values without a change' => $rotated + ['command' => 'app-key:reencrypt --dry-run', 'exit' => 1, 'idle' => true, 'different' => $onlyNew],
        'asks before it changes the values' => $rotated + ['command' => 'app-key:reencrypt', 'input' => "no\n", 'exit' => 1, 'idle' => true, 'different' => $onlyNew],
        'starts after an answer' => $rotated + ['command' => 'app-key:reencrypt', 'input' => "yes\n", 'exit' => 1, 'different' => $onlyNew],
        'cannot decrypt without the old key' => ['env' => ['APP_PREVIOUS_KEYS' => ''], 'config' => fn () => $keys([])] + $rotated + ['command' => 'app-key:reencrypt --force', 'exit' => 1, 'idle' => true, 'different' => $onlyNew],
    ],
];
