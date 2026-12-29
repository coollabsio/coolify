<?php

use App\Models\PrivateKey;
use Illuminate\Support\Facades\Hash;

// The key that install.sh made.
$withKey = fn (string $storage) => file_put_contents("$storage/app/ssh/keys/id.root@host.docker.internal", PrivateKey::factory()->make()->private_key);
$root = ['ROOT_USERNAME' => '', 'ROOT_USER_EMAIL' => 'Root@Example.com', 'ROOT_USER_PASSWORD' => 'A-g00d-password'];
$seeder = ['command' => 'start:seeder', 'php' => 'db:seed --class=ProductionSeeder --force', 'curl' => ['203.0.113.9', '2001:db8::9']];

/** The names of the seeders in the output, and random values. */
$random = function (array $result): array {
    $result['output'] = array_values(array_filter($result['output'], fn (string $line): bool => ! preg_match('/RUNNING|DONE|Seeding database|Seeder is enabled|coolify\.$|^io\/docs|Please read the/', $line)));
    if (isset($result['rows']['instance_settings']['added'][0])) {
        $minute = &$result['rows']['instance_settings']['added'][0]['auto_update_frequency'];
        $minute = preg_replace('/^[0-5]?\d /', '<minute> ', $minute);
    }
    if (isset($result['rows']['users']['added'][0])) {
        $password = &$result['rows']['users']['added'][0]['password'];
        $password = Hash::check('A-g00d-password', $password) ? 'the password' : 'another password';
    }
    // The new user has read the popup of the installed release. Go also stores that for a release without a popup.
    unset($result['rows']['user_changelog_reads']);

    return $result;
};
$case = fn (array $case): array => $case + $seeder + ['different' => $random];

return [
    'seed' => fn () => null,
    'cases' => [
        'installs with the key of the host and a root user' => $case([
            'before' => $withKey, 'env' => $root,
            'check' => function (array $result) {
                expect($result['rows']['users']['added'][0]['email'])->toBe('root@example.com')
                    ->and($result['rows']['servers']['added'][0]['ip'])->toBe('host.docker.internal')
                    ->and($result['rows']['instance_settings']['added'][0]['is_registration_enabled'])->toBeFalse()
                    ->and($result['rows']['instance_settings']['added'][0]['public_ipv4'])->toBe('203.0.113.9')
                    ->and($result['rows']['oauth_settings']['added'])->toHaveCount(11)
                    ->and(array_column($result['queued'], 'class'))->toContain('App\Actions\Proxy\StartProxy', 'App\Jobs\CheckAndStartSentinelJob')
                    ->and(implode(' ', array_keys($result['files'])))->toContain('app/ssh/keys/ssh_key@')->not->toContain('id.root');
            },
        ]),
        'installs without a key and without a root user' => $case(['curl' => ['', 'no address']]),
        'installs on Cloud' => $case(['env' => ['SELF_HOSTED' => 'false'], 'config' => ['constants.coolify.self_hosted' => false]]),
        'refuses a weak password and a wrong name' => $case(['command' => 'db:seed --class=RootUserSeeder --force', 'php' => null, 'idle' => true, 'env' => ['ROOT_USERNAME' => 'a!', 'ROOT_USER_EMAIL' => 'root', 'ROOT_USER_PASSWORD' => 'longpassword']]),
        'refuses a leaked password' => $case(['command' => 'db:seed --class=RootUserSeeder --force', 'php' => null, 'env' => $root,
            'http' => [['match' => 'https://api.pwnedpasswords.com/range/', 'body' => substr(strtoupper(sha1('A-g00d-password')), 5).':12']],
            'check' => fn (array $result) => expect($result['rows'])->toBe([])]),
    ],
];
