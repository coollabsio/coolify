<?php

use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

const PROFILE_PAGE = ['X-Inertia' => 'true', 'X-Requested-With' => 'XMLHttpRequest', 'Referer' => LaravelGoWebLab::ORIGIN.'/profile?ui=svelte&a=1'];

function profileUser(LaravelGoWebLab $lab, array $attributes, string $user = 'owner'): void
{
    DB::table('users')->where('id', $lab->ids['users'][$user])->update($attributes);
}

function profileToken(LaravelGoWebBrowser $browser): array
{
    return ['X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP'])];
}

function profilePasskey(LaravelGoWebLab $lab, string $user, string $name, string $time, ?string $aaguid, ?string $used = null): int
{
    return DB::table('passkeys')->insertGetId(['user_id' => $lab->ids['users'][$user], 'name' => $name, 'credential_id' => "$user-$name", 'credential' => json_encode(['aaguid' => $aaguid]), 'last_used_at' => $used, 'created_at' => $time, 'updated_at' => $time]);
}

describe('account profile', function () {
    it('shows', function (string $user, ?Closure $prepare = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $prepare) {
            $prepare && $prepare($lab);
            $browser->login($user);
            $browser->get('/profile?ui=svelte');
            $browser->visit('/profile');
        });
    })->with([
        ['owner'], ['member'], ['root'], ['undecided'],
        'the only owner' => ['owner', fn (LaravelGoWebLab $lab) => DB::table('team_user')->where('team_id', $lab->ids['teams']['bakery'])->whereNotIn('user_id', [$lab->ids['users']['owner'], $lab->ids['users']['member']])->delete()],
        'alone' => ['owner', fn (LaravelGoWebLab $lab) => DB::table('team_user')->where('user_id', '!=', $lab->ids['users']['owner'])->delete()],
        'alone in the root team' => ['member', function (LaravelGoWebLab $lab) {
            DB::table('team_user')->where('team_id', 0)->delete();
            DB::table('team_user')->insert(['team_id' => 0, 'user_id' => $lab->ids['users']['member'], 'role' => 'member']);
            profileUser($lab, ['current_team_id' => $lab->ids['teams']['bakery']], 'member');
        }],
        'with a pending address' => ['owner', fn (LaravelGoWebLab $lab) => profileUser($lab, ['pending_email' => 'new@example.com', 'email_change_code' => '123456', 'email_change_code_expires_at' => now()->addMinutes(5)])],
        'with an expired address' => ['owner', fn (LaravelGoWebLab $lab) => profileUser($lab, ['name' => 'émile <b>', 'pending_email' => 'new@example.com', 'email_change_code' => '123456', 'email_change_code_expires_at' => now()->subMinute()])],
        'with an avatar and passkeys' => ['member', function (LaravelGoWebLab $lab) {
            profileUser($lab, ['avatar_path' => 'avatars/1.jpg', 'avatar_storage_type' => 'local'], 'member');
            profilePasskey($lab, 'member', 'Old', '2026-01-01 00:00:00', 'bada5566-a7aa-401f-bd96-45619a55120d', '2026-02-01 00:00:00');
            profilePasskey($lab, 'member', 'New', '2026-03-01 00:00:00', 'unknown');
            profilePasskey($lab, 'member', 'None', '2025-03-01 00:00:00', null);
            profilePasskey($lab, 'owner', 'Foreign', '2026-01-01 00:00:00', null);
        }],
        'without passkeys' => ['owner', fn () => DB::table('instance_settings')->update(['is_passkey_enabled' => false])],
        'with single sign-on' => ['owner', fn (LaravelGoWebLab $lab) => DB::table('oauth_identities')->insert(array_map(fn (string $provider): array => ['user_id' => $lab->ids['users']['owner'], 'provider' => $provider, 'issuer' => $provider, 'provider_user_id' => '2', 'created_at' => now(), 'updated_at' => now()], ['github', 'oidc']))],
        'with another provider' => ['owner', fn (LaravelGoWebLab $lab) => DB::table('oauth_identities')->insert(['user_id' => $lab->ids['users']['owner'], 'provider' => 'google_work', 'issuer' => 'x', 'provider_user_id' => '2', 'created_at' => now(), 'updated_at' => now()])],
    ]);

    it('needs a user', function (string $method, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($method, $path) {
            $runtime = $browser->runtime;
            $browser->on('php')->get('/login?ui=svelte');
            $browser->on($runtime)->send($method, $path, [], [...profileToken($browser), ...ACCOUNT_JSON]);
        });
    })->with([['GET', '/profile?ui=svelte'], ['POST', '/profile'], ['DELETE', '/profile'], ['POST', '/profile/avatar'], ['DELETE', '/profile/avatar'], ['GET', '/profile/avatar'], ['POST', '/profile/email'], ['POST', '/profile/email/verify'], ['POST', '/profile/email/resend'], ['DELETE', '/profile/email'],
        ['PUT', '/profile/password'], ['POST', '/profile/passkeys/registered'], ['PATCH', '/profile/passkeys/1'], ['GET', '/project/project-shop/icon']]);

    it('saves the name', function (array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form) {
            $browser->login();
            $browser->post('/profile', $form, PROFILE_PAGE);
            $browser->visit('/profile');
        });
    })->with([[['name' => ' New <b> ']], [['name' => 'owner']], [['name' => '']], [[]], [['name' => ['a']]], [['name' => 'x', 'email' => 'other@example.com']]]);

    it('keeps an avatar', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->login('member');
            $browser->get('/profile/avatar?ui=svelte');
            accountUpload($browser, '/profile/avatar', [], accountPicture());
            expect($browser->get('/profile/avatar')->body)->toBe(accountPicture());
            accountUpload($browser, '/profile/avatar', [], 'x');
            accountUpload($browser, '/profile/avatar', [], null);
            $browser->send('DELETE', '/profile/avatar', [], [...profileToken($browser), ...PROFILE_PAGE]);
            $browser->get('/profile/avatar?ui=svelte');
        });
    });

    it('shows the icon of a project', function (string $user, string $project) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $project) {
            $directory = $lab->world->directory.'/storage/app/images/icons';
            is_dir($directory) || mkdir($directory, 0700, true);
            file_put_contents("$directory/blog.png", 'picture');
            $browser->login($user);
            $browser->get("/project/$project/icon?ui=svelte");
        });
    })->with([['owner', 'project-blog'], ['granted', 'project-blog'], ['owner', 'project-shop'], ['owner', 'project-cars'], ['owner', 'project-x'], ['root', 'project-blog']]);
});

describe('account email address', function () {
    it('changes', function (?Closure $prepare, array $steps, string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($prepare, $steps, $user) {
            $browser->random(['email_change_code', 'verificationCode', 'expiresAt']);
            DB::table('instance_settings')->update(['smtp_enabled' => true]);
            $prepare && $prepare($lab);
            $browser->login($user);
            foreach ($steps as [$method, $path, $form]) {
                if (($form['email_verification_code'] ?? null) === 'sent') {
                    $form['email_verification_code'] = DB::table('users')->where('id', $lab->ids['users'][$user])->value('email_change_code');
                }
                $browser->send($method, "/profile/email$path", $form, [...profileToken($browser), ...PROFILE_PAGE]);
            }
        });
    })->with(function () {
        $pending = fn (int $minutes, array $more = []) => fn (LaravelGoWebLab $lab) => profileUser($lab, ['pending_email' => 'New@Example.com', 'email_change_code' => '123456', 'email_change_code_expires_at' => now()->addSeconds($minutes * 60 + 30), ...$more]);
        $code = fn (?string $code): array => ['POST', '/verify', ['email_verification_code' => $code]];

        return [
            'all steps' => [null, [['POST', '', ['new_email' => 'New@Example.com']], $code('sent')]],
            'too often' => [null, [['POST', '', ['new_email' => 'New@Example.com']], ['POST', '', ['new_email' => 'New@Example.com']]]],
            'bad addresses' => [null, [['POST', '', []], ['POST', '', ['new_email' => 'x']], ['POST', '', ['new_email' => 'member@coolify.test']], ['POST', '', ['new_email' => ['a']]]]],
            'without email settings' => [fn () => DB::table('instance_settings')->update(['smtp_enabled' => false]), [['POST', '', ['new_email' => 'a@example.com']]]],
            'with single sign-on' => [null, [['POST', '', ['new_email' => 'a@example.com']], $code('123456'), ['POST', '/resend', []], ['DELETE', '', []]], 'sso'],
            'bad codes' => [$pending(5), [$code(''), $code('1'), $code('111111'), $code('123456')]],
            'too many codes' => [$pending(5), [$code('111111'), $code('111111'), $code('111111'), $code('111111'), $code('111111'), $code('123456')]],
            'expired code' => [$pending(-2), [$code('123456'), ['POST', '/resend', []]]],
            'resent too early' => [$pending(8), [['POST', '/resend', []]]],
            'resent' => [$pending(3), [['POST', '/resend', []], $code('sent')]],
            'cancelled' => [$pending(3), [['DELETE', '', []], ['POST', '/resend', []]]],
        ];
    });
});

describe('account password and passkeys', function () {
    it('changes the password', function (array $forms, string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($forms, $user) {
            (new LaravelGoWebBrowser($lab, $browser->runtime))->login($user);
            $browser->login($user);
            foreach ($forms as $form) {
                $browser->send('PUT', '/profile/password', $form, [...profileToken($browser), ...PROFILE_PAGE]);
            }
            $browser->visit('/profile');
        });
    })->with([
        'right' => [[['current_password' => LARAVEL_GO_WEB_PASSWORD, 'new_password' => 'Another-long-password-1', 'new_password_confirmation' => 'Another-long-password-1']]],
        'wrong' => [array_fill(0, 6, ['current_password' => 'x', 'new_password' => 'Another-long-password-1', 'new_password_confirmation' => 'Another-long-password-1'])],
        'bad values' => [[[], ['current_password' => LARAVEL_GO_WEB_PASSWORD, 'new_password' => 'a', 'new_password_confirmation' => 'b'], ['current_password' => LARAVEL_GO_WEB_PASSWORD, 'new_password' => 'Another-long-password-1']]],
    ]);

    it('renames a passkey', function (string $which, mixed $name, bool $enabled = true) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($which, $name, $enabled) {
            DB::table('instance_settings')->update(['is_passkey_enabled' => $enabled]);
            $ids = ['own' => profilePasskey($lab, 'owner', 'Key', '2026-01-01 00:00:00', null), 'foreign' => profilePasskey($lab, 'member', 'Key', '2026-01-01 00:00:00', null)];
            $browser->login();
            $browser->send('PATCH', '/profile/passkeys/'.($ids[$which] ?? $which), ['name' => $name], [...profileToken($browser), ...PROFILE_PAGE]);
            $browser->post('/profile/passkeys/registered', [], PROFILE_PAGE);
        });
    })->with([['own', ' Laptop <b> '], ['own', 'Key'], ['own', ''], ['own', str_repeat('a', 256)], ['own', ['a']], ['foreign', 'x'], ['9999', 'x'], ['own', 'x', false]]);
});

describe('account removal', function () {
    it('deletes the own account', function (string $user, ?Closure $prepare = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $prepare) {
            teamToken($lab, $user, 'bakery');
            teamToken($lab, $user, 'garage');
            DB::table('user_changelog_reads')->insert(['user_id' => $lab->ids['users'][$user], 'release_tag' => 'v4.0.0', 'read_at' => now(), 'created_at' => now(), 'updated_at' => now()]);
            DB::table('password_reset_tokens')->insert(['email' => "$user@coolify.test", 'token' => 'x', 'created_at' => now()]);
            $prepare && $prepare($lab);
            $browser->login($user);
            $browser->send('DELETE', '/profile', ['password' => 'wrong'], [...profileToken($browser), ...ACCOUNT_JSON]);
            $browser->send('DELETE', '/profile', ['password' => LARAVEL_GO_WEB_PASSWORD], [...profileToken($browser), ...ACCOUNT_JSON]);
            $browser->visit('/profile');
        });
    })->with([
        'owner' => ['owner'], 'member' => ['member'], 'root' => ['root'], 'admin without a password' => ['undecided'],
        'the only owner with an admin' => ['owner', fn (LaravelGoWebLab $lab) => DB::table('team_user')->where('team_id', $lab->ids['teams']['bakery'])->whereIn('user_id', [$lab->ids['users']['undecided'], $lab->ids['users']['forced'], $lab->ids['users']['sso']])->delete()],
        'the only owner with members' => ['owner', fn (LaravelGoWebLab $lab) => DB::table('team_user')->whereIn('user_id', [$lab->ids['users']['undecided'], $lab->ids['users']['forced'], $lab->ids['users']['guarded'], $lab->ids['users']['sso']])->delete()],
        'alone in an empty team' => ['new', function (LaravelGoWebLab $lab) {
            $id = $lab->ids['teams']['new'];
            DB::table('teams')->where('id', $id)->update(['show_boarding' => false]);
            teamInvitation($lab, ['team_id' => $id]);
            DB::table('tags')->insert(['uuid' => 'tag-1', 'name' => 'a', 'team_id' => $id]);
            DB::table('cloud_provider_tokens')->insert(['uuid' => 'token-1', 'team_id' => $id, 'provider' => 'hetzner', 'token' => Crypt::encryptString('x'), 'name' => 'x']);
            profileUser($lab, ['avatar_path' => 'avatars/9.jpg', 'avatar_storage_type' => 'local'], 'new');
        }],
        'with a picture' => ['member', fn (LaravelGoWebLab $lab) => profileUser($lab, ['avatar_path' => 'avatars/2.jpg', 'avatar_storage_type' => 'local', 'name' => 'Bakery'], 'member')],
    ]);
});

describe('account other pages', function () {
    it('show the image scans and no subscription', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $user === '' ? $browser->get('/login?ui=svelte') : accountLogin($browser, $user);
            foreach (['/settings/image-scanning', '/team/image-scanning', '/subscription', '/subscription/new'] as $path) {
                $browser->get("$path?ui=svelte");
                $browser->visit($path);
            }
        });
    })->with(['', 'owner', 'member', 'granted', 'guarded', 'root']);
});
