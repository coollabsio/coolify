<?php

use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\User;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Hash;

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
// The checks of the proxy ports run at the same time.
$case = fn (array $case): array => $case + $seeder + ['different' => $random, 'unordered' => true];

return [
    // An installation after its first start.
    'seed' => function () {
        ob_start();
        Artisan::call('db:seed', ['--class' => 'ProductionSeeder', '--force' => true]);
        ob_end_clean();
        PrivateKey::factory()->create(['id' => 0, 'team_id' => 0]);
    },
    'cases' => [
        'changes nothing but the keys at the second start' => $case([
            'ssh' => [['match' => 'docker inspect', 'stdout' => '[]', 'optional' => true]],
            'check' => fn (array $result) => expect(array_keys($result['rows']))->not->toContain('teams', 'users', 'oauth_settings', 'github_apps', 'private_keys'),
        ]),
        'creates the providers of an old release again with new ids' => $case(['before' => function () {
            DB::table('oauth_settings')->whereIn('provider', ['authentik', 'infomaniak', 'zitadel'])->delete();
            DB::table('oauth_settings')->where('provider', 'azure')->update(['id' => 0, 'client_id' => 'azure-client']);
            // PHP copies the rows in the order of the table on disk.
            DB::statement('CLUSTER oauth_settings USING oauth_settings_pkey');
        }]),
        'fills only the public address that is missing' => $case(['before' => function () {
            InstanceSettings::query()->update(['public_ipv4' => '198.51.100.1', 'public_ipv6' => null]);
        }]),
        'gives a server without a token a new one' => $case(['before' => function () {
            Server::factory()->create(['id' => 7, 'team_id' => 0, 'private_key_id' => 0, 'ip' => '192.0.2.7']);
            DB::table('server_settings')->where('server_id', 7)->update(['is_reachable' => true, 'is_usable' => true, 'sentinel_token' => null, 'sentinel_custom_url' => null]);
        }]),
        'adds the root user to the root team' => $case(['before' => function () {
            User::factory()->create(['id' => 0]);
            DB::table('team_user')->delete();
        }]),
        'creates only the root user' => $case(['command' => 'db:seed --class=RootUserSeeder --force', 'php' => null, 'env' => ['ROOT_USERNAME' => 'Jane Doe'] + $root]),
        'keeps the root user' => $case(['command' => 'db:seed --class=RootUserSeeder --force', 'php' => null, 'env' => $root, 'idle' => true, 'before' => function () {
            User::factory()->create(['id' => 0]);
        }]),
    ],
];
