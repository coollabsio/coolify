<?php

use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Hash;

/** The hash of a password has a random salt. */
$password = function (string $expected): Closure {
    return function (array $result) use ($expected): array {
        $change = &$result['rows']['users']['changed'][0]['password'];
        if (isset($change)) {
            $change = Hash::check($expected, $change[1]) ? 'the new password' : 'another password';
        }

        return $result;
    };
};

/** Nobody knows the new password, so only the change is equal. */
$unusable = function (array $result): array {
    foreach (['password', 'remember_token'] as $column) {
        if (isset($result['rows']['users']['changed'][5][$column])) {
            $result['rows']['users']['changed'][5][$column] = 'changed';
        }
    }

    return $result;
};

return [
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        Team::factory()->create(['id' => 0]);
        User::factory()->create(['id' => 0, 'email' => 'root@example.com']);
        User::factory()->create(['id' => 5, 'email' => 'taken@example.com', 'created_by_invitation' => true, 'two_factor_secret' => 'x']);
        foreach ([[0, 'https://git.old.example.com', '7'], [5, 'https://git.old.example.com', '8'], [5, 'https://github.com', '8']] as [$user, $issuer, $id]) {
            DB::table('oauth_identities')->insert(['user_id' => $user, 'provider' => str_contains($issuer, 'github') ? 'github' : 'gitlab', 'issuer' => $issuer, 'provider_user_id' => $id]);
        }
        DB::table('sessions')->insert([['id' => 'root', 'user_id' => 0, 'payload' => '', 'last_activity' => 1], ['id' => 'other', 'user_id' => 5, 'payload' => '', 'last_activity' => 1]]);
    },
    'cases' => [
        'resets the password of the root user and ends the sessions' => [
            'command' => 'root:reset-password', 'input' => "N3w-password!\nN3w-password!\n", 'different' => $password('N3w-password!'),
            'check' => fn (array $result) => expect($result['rows']['sessions']['removed'])->toBe(['root'])->and($result['rows']['users']['changed'][0]['password'])->toBe('the new password'),
        ],
        'refuses two different passwords' => ['command' => 'root:reset-password', 'input' => "one\ntwo\n", 'idle' => true, 'exit' => 1],
        'changes the email of the root user' => ['command' => 'root:change-email', 'input' => "New@Example.com\n"],
        'refuses an email of another user' => ['command' => 'root:change-email', 'input' => "Taken@example.com\n", 'exit' => 1, 'idle' => true],
        'refuses text that is no email' => ['command' => 'root:change-email', 'input' => "root\n", 'exit' => 1, 'idle' => true],
        'lets the next sign-in link an invited account' => ['command' => 'user:allow-sso-link taken@example.com --force', 'different' => $unusable],
        'asks before it lets a sign-in link an account' => ['command' => 'user:allow-sso-link taken@example.com', 'input' => "no\n", 'exit' => 1, 'idle' => true],
        'knows no account with the email' => ['command' => 'user:allow-sso-link nobody@example.com --force', 'exit' => 1, 'idle' => true],
        'removes the two-factor authentication of an account' => [
            'command' => 'user:reset-2fa Taken@example.com', 'input' => "yes\n", 'runtimes' => ['go'],
            'check' => function (array $result) {
                expect($result['rows']['users']['changed'][5]['two_factor_secret'])->toBe(['x', null])
                    ->and($result['rows']['users']['changed'][5])->not->toHaveKey('password')
                    ->and($result['rows']['sessions']['removed'] ?? [])->toBe([]);
            },
        ],
        'keeps the two-factor authentication without the consent' => ['command' => 'user:reset-2fa taken@example.com', 'input' => "no\n", 'exit' => 1, 'runtimes' => ['go'], 'check' => fn (array $result) => expect($result['rows'])->toBe([])],
        'takes the root user without an email' => ['command' => 'user:reset-2fa', 'runtimes' => ['go'], 'check' => fn (array $result) => expect($result['output'])->toBe(['root@example.com has no two-factor authentication.'])],
        'moves the identities of a renamed GitLab' => ['command' => 'oauth:rekey gitlab --from=https://git.old.example.com --to=https://git.example.com --force'],
        'finds no identity to move' => ['command' => 'oauth:rekey gitlab --from=https://other.example.com --to=https://git.example.com --force', 'exit' => 0, 'idle' => true],
        'creates an API token and enables the API' => [
            'command' => 'api:token ci --abilities=read,deploy --days=30', 'runtimes' => ['go'],
            'before' => fn () => DB::table('team_user')->insertOrIgnore(['user_id' => 0, 'team_id' => 0, 'role' => 'owner']),
            'check' => function (array $result) {
                $token = Arr::first($result['rows']['personal_access_tokens']['added']);
                expect($result['rows']['instance_settings']['changed'][0]['is_api_enabled'])->toBe([false, true])
                    ->and($token)->toMatchArray(['name' => 'ci', 'tokenable_id' => 0, 'team_id' => '0', 'abilities' => ['read', 'deploy']])
                    ->and((string) $token['expires_at'])->toStartWith('2026-04-03')
                    ->and(end($result['output']))->toMatch('/^\\d+\\|[A-Za-z0-9]{48}$/');
            },
        ],
        'refuses an unknown ability for an API token' => ['command' => 'api:token ci --abilities=read,admin', 'exit' => 1, 'runtimes' => ['go'], 'check' => fn (array $result) => expect($result['rows'])->toBe([])],
        'refuses an unknown provider' => ['command' => 'oauth:rekey nothing --from=a --force', 'exit' => 1, 'idle' => true],
    ],
];
