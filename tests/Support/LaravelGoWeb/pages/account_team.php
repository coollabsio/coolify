<?php

use App\Models\User;
use GuzzleHttp\Client;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

const TEAM_PAGE = ['X-Inertia' => 'true', 'X-Requested-With' => 'XMLHttpRequest', 'Referer' => LaravelGoWebLab::ORIGIN.'/team?ui=svelte'];

/** Sends a file with a form, as the browser does. */
function accountUpload(LaravelGoWebBrowser $browser, string $path, array $form, ?string $file, string $name = 'avatar.jpg', string $field = 'avatar'): LaravelGoWebReply
{
    $parts = [];
    foreach ($form as $key => $value) {
        $parts[] = ['name' => $key, 'contents' => (string) $value];
    }
    if ($file !== null) {
        $parts[] = ['name' => $field, 'contents' => $file, 'filename' => $name];
    }
    $cookies = implode('; ', array_map(fn (string $name, string $value): string => "$name=$value", array_keys($browser->cookies), $browser->cookies));

    return new LaravelGoWebReply($browser, (new Client)->post('http://127.0.0.1:'.$browser->lab->port($browser->runtime).$path, [
        'http_errors' => false, 'allow_redirects' => false, 'timeout' => 20, 'multipart' => $parts,
        'headers' => ['Host' => LaravelGoWebLab::HOST, 'User-Agent' => 'Lab/1.0', 'Cookie' => $cookies, 'X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP']), ...TEAM_PAGE],
    ]));
}

/** A gray JPEG of 8 by 8 pixels, which PHP stores without a change. */
function accountPicture(): string
{
    return base64_decode('/9j/2wCEAAgGBgcGBQgHBwcJCQgKDBQNDAsLDBkSEw8UHRofHh0aHBwgJC4nICIsIxwcKDcpLDAxNDQ0Hyc5PTgyPC4zNDIBCQkJDAsMGA0NGDIhHCEyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMv/AAAsIAAgACAEBEQD/xADSAAABBQEBAQEBAQAAAAAAAAAAAQIDBAUGBwgJCgsQAAIBAwMCBAMFBQQEAAABfQECAwAEEQUSITFBBhNRYQcicRQygZGhCCNCscEVUtHwJDNicoIJChYXGBkaJSYnKCkqNDU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6g4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2drh4uPk5ebn6Onq8fLz9PX29/j5+v/aAAgBAQAAPwD5/r//2Q==');
}

/** The database gives the members of a team in no fixed order. */
function sortMembers(LaravelGoWebBrowser $browser): void
{
    foreach ($browser->log as $reply) {
        $page = is_array($reply['body'] ?? null) ? $reply['body']['page'] ?? null : $reply['body'] ?? null;
        foreach (['members', 'teams'] as $list) {
            if (isset($page->props->$list)) {
                $page->props->$list = collect($page->props->$list)->sortBy('id')->values()->all();
            }
        }
    }
}

function teamMembers(LaravelGoWebBrowser $browser, string $path = '/team/members'): void
{
    $browser->visit($path);
    sortMembers($browser);
}

function teamInvitation(LaravelGoWebLab $lab, array $attributes = []): int
{
    $row = ['team_id' => $lab->ids['teams']['bakery'], 'uuid' => 'invitation-'.($attributes['email'] ?? 'new'), 'email' => 'guest@example.com', 'role' => 'member', 'via' => 'link',
        'link' => 'https://coolify.test/invitations/x', 'access' => null, 'created_at' => now(), 'updated_at' => now(), ...$attributes];

    return DB::table('team_invitations')->insertGetId([...$row, 'link' => Crypt::encryptString($row['link'])]);
}

function teamToken(LaravelGoWebLab $lab, string $user, string|int $team, string $name = 'CI'): void
{
    DB::table('personal_access_tokens')->insert(['tokenable_type' => User::class, 'tokenable_id' => $lab->ids['users'][$user], 'name' => $name, 'token' => hash('sha256', "$user$team$name"),
        'team_id' => $lab->ids['teams'][$team] ?? $team, 'abilities' => '["read"]', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
}

function teamEvents(LaravelGoWebLab $lab): void
{
    $changes = ['name' => ['old' => 'a/b', 'new' => null], 'is_static' => ['old' => true, 'new' => false], 'ports' => ['old' => ['80/tcp', 'é'], 'new' => 3], 'health_check' => ['new' => ['a' => 1.5]]];
    foreach ([
        ['bakery', 'ui.application.updated', 'ui', 'updated', 'owner', 'owner@coolify.test', null, 'Shop Updated', $changes, '2026-03-04 05:06:07'],
        ['bakery', 'api.server.deleted', 'api', 'deleted', 'Zoe_%', null, 'Token 1', 'Node Deleted', [], '2025-12-31 23:59:59'],
        ['bakery', 'system.api_token.revoked', 'system', 'revoked', null, null, null, 'CI Revoked', null, '2025-12-31 23:59:59'],
        ['bakery', 'ui.team_member.role_updated', 'ui', 'role_updated', '0', '', '', 'member Role Updated', null, now()->startOfDay()->subDays(3)->toDateTimeString()],
        ['garage', 'ui.application.updated', 'ui', 'updated', 'owner', null, null, 'Foreign', null, '2026-03-04 05:06:07'],
        [0, 'ui.root.updated', 'ui', 'updated', 'root', null, null, 'Root', null, '2026-03-04 05:06:07'],
        [null, 'ui.instance.upgrade_started', 'ui', 'upgrade_started', 'root', null, null, 'Instance', null, '2026-03-05 05:06:07'],
    ] as [$team, $event, $source, $action, $actor, $email, $token, $description, $changed, $time]) {
        DB::table('audit_events')->insert(['team_id' => $team === null ? null : ($lab->ids['teams'][$team] ?? $team), 'event' => $event, 'source' => $source, 'action' => $action, 'level' => 'info',
            'actor_type' => $source === 'system' ? 'system' : 'user', 'actor_name' => $actor, 'actor_email' => $email, 'actor_token_name' => $token, 'description' => $description,
            'metadata' => '{}', 'changes' => $changed === null ? null : Crypt::encryptString(json_encode($changed)), 'created_at' => $time]);
    }
}

describe('account team pages', function () {
    it('shows', function (string $path, string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($path, $user) {
            teamInvitation($lab, ['access' => '[{"scope":"team","uuid":null,"levels":["read","deploy"]},{"scope":"project","uuid":"a","levels":["read"]}]']);
            teamInvitation($lab, ['email' => 'admin@example.com', 'role' => 'admin', 'via' => 'email']);
            teamInvitation($lab, ['email' => 'foreign@example.com', 'team_id' => $lab->ids['teams']['garage']]);
            DB::table('users')->where('id', $lab->ids['users']['guarded'])->update(['avatar_path' => 'avatars/1.jpg', 'avatar_storage_type' => 'local', 'updated_at' => '2026-01-01']);
            teamEvents($lab);
            accountLogin($browser, $user);
            // The sign-in is less than a second ago, or more.
            DB::table('audit_events')->where('event', 'auth.user.login_succeeded')->update(['created_at' => '2026-01-01']);
            $browser->get("$path?ui=svelte");
            sortMembers($browser);
            teamMembers($browser, $path);
        });
    })->with(['/team', '/team/members', '/team/audit-log', '/team/admin', '/team/danger'])->with(['owner', 'member', 'granted', 'sso-admin' => 'guarded', 'root']);

    it('follows the session team', function (string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($path) {
            DB::table('instance_settings')->update(['is_wire_navigate_enabled' => false, 'smtp_enabled' => true, 'smtp_host' => 'mail']);
            DB::table('users')->where('id', $lab->ids['users']['owner'])->update(['current_team_id' => $lab->ids['teams']['garage']]);
            $browser->login();
            DB::table('audit_events')->where('event', 'auth.user.login_succeeded')->update(['created_at' => '2026-01-01']);
            teamMembers($browser, $path);
        });
    })->with(['/team', '/team/members', '/team/audit-log', '/team/danger']);

    it('filters the audit log', function (string $query) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($query) {
            teamEvents($lab);
            for ($i = 0; $i < 12; $i++) {
                DB::table('audit_events')->insert(['team_id' => $lab->ids['teams']['bakery'], 'event' => 'ui.many.seen', 'source' => 'ui', 'action' => 'seen', 'level' => 'info', 'actor_type' => 'user', 'actor_name' => "A$i", 'description' => "Seen $i", 'metadata' => '{}', 'created_at' => '2026-02-02 02:02:02']);
            }
            $browser->login();
            DB::table('audit_events')->where('event', 'auth.user.login_succeeded')->update(['created_at' => '2026-01-01']);
            $browser->visit("/team/audit-log?$query");
        });
    })->with(['search=Node', 'search=%20Zoe_%25%20', 'search=nothing', 'search=owner@coolify', 'action=updated', 'source=api', 'action=x&source=ui', 'perPage=1', 'perPage=500&sort=time-asc', 'perPage=&sort=actor-asc',
        'perPage=10&page=2&sort=activity-desc', 'perPage=10&page=9', 'page=0', 'page=x', 'page=-1', 'sort=source-asc', 'sort=time-desc', 'sort=x-asc', 'sort=time', 'sort[]=a&search[]=b&action[]=c&perPage[]=5', 'search=']);

    it('filters the users of the instance', function (string $query) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($query) {
            $browser->login('root');
            $browser->visit("/team/admin?$query");
        });
    })->with(['search=owner', 'search=%20COOLIFY', 'search=o&perPage=2&page=2', 'teamFilter=current', 'teamFilter=outside&sort=email_desc', 'teamFilter=x&sort=x', 'sort=name_desc', 'sort=email_asc&perPage=0', 'perPage=1000']);
});

describe('account team settings', function () {
    it('saves', function (string $user, array $form, string $team = 'bakery') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $form, $team) {
            accountLogin($browser, $user);
            // The page always sends every toggle.
            $toggles = $form === [] ? [] : ['is_mcp_server_enabled' => '1', 'is_build_server_fallback_enabled' => '1', 'is_two_factor_required' => '0', 'is_terminal_api_enabled' => '0'];
            $browser->post('/team', ['teamId' => $lab->ids['teams'][$team] ?? $team, ...$toggles, ...$form], TEAM_PAGE);
            $browser->visit('/team');
        });
    })->with([
        'all' => ['owner', ['name' => ' New name ', 'description' => 'About us (new)', 'is_mcp_server_enabled' => '0', 'is_build_server_fallback_enabled' => '0', 'is_two_factor_required' => '0', 'is_terminal_api_enabled' => '1']],
        'loaded toggles' => ['owner', ['name' => 'Bakery', 'is_mcp_server_enabled' => '1', 'is_terminal_api_enabled' => '0', 'loadedToggles' => ['is_mcp_server_enabled' => '1', 'is_terminal_api_enabled' => '1']]],
        'without a second factor' => ['owner', ['name' => 'Other', 'is_two_factor_required' => '1']],
        'with a second factor' => ['owner', ['name' => 'Other', 'is_two_factor_required' => '1', 'loadedToggles' => ['is_two_factor_required' => '1']]],
        'nothing' => ['owner', []],
        'bad values' => ['owner', ['name' => str_repeat('a', 256), 'description' => '<script>{{', 'is_mcp_server_enabled' => 'x']],
        'bad name' => ['owner', ['name' => 'a`$(b)']],
        'bad description' => ['owner', ['name' => 'Bakery', 'description' => 'About <b>']],
        'member' => ['member', ['name' => 'Mine']],
        'admin' => ['guarded', ['name' => 'Mine']],
        'other team of the user' => ['owner', ['name' => 'Garage 2'], 'garage'],
        'foreign team' => ['owner', ['name' => 'Mine'], 'strict'],
        'no team' => ['owner', ['name' => 'Mine'], 'x'],
    ]);

    it('keeps a picture', function (string $user, string $team = 'bakery') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $team) {
            accountLogin($browser, $user);
            $form = ['teamId' => $lab->ids['teams'][$team]];
            $picture = accountPicture();
            accountUpload($browser, '/team/avatar', $form, $picture);
            $shown = $browser->get("/team/{$form['teamId']}/avatar?ui=svelte");
            accountUpload($browser, '/team/avatar', $form, null);
            accountUpload($browser, '/team/avatar', $form, 'not a picture');
            accountUpload($browser, '/team/avatar', $form, $picture, 'avatar.txt');
            $browser->send('DELETE', '/team/avatar', $form, ['X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP']), ...TEAM_PAGE]);
            $browser->get("/team/{$form['teamId']}/avatar?ui=svelte");
            $browser->get('/team/9999/avatar?ui=svelte');
            sortMembers($browser);

            expect($shown->status === 200 ? $shown->body === $picture : null)->toBe($user === 'owner' && $team !== 'strict' ? true : null);
        });
    })->with([['owner'], ['member'], ['owner', 'garage'], ['owner', 'strict']]);

    it('shows the picture of a user', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user) {
            foreach (['member', 'strict', $user] as $name) {
                $path = "avatars/{$lab->ids['users'][$name]}/avatar.jpg";
                $file = "{$lab->world->directory}/storage/app/images/$path";
                is_dir(dirname($file)) || mkdir(dirname($file), 0700, true);
                file_put_contents($file, accountPicture());
                DB::table('users')->where('id', $lab->ids['users'][$name])->update(['avatar_path' => $path, 'avatar_storage_type' => 'local']);
            }
            accountLogin($browser, $user);
            foreach (['owner', 'member', 'strict', 'forced', $user] as $name) {
                $browser->get("/team/members/{$lab->ids['users'][$name]}/avatar?ui=svelte");
            }
            $browser->get('/team/members/9999/avatar?ui=svelte');
        });
    })->with(['owner', 'root']);
});

describe('account team members', function () {
    it('gets another role', function (string $actor, string $member, mixed $role, string $team = 'bakery') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($actor, $member, $role, $team) {
            foreach (['bakery', 'garage'] as $name) {
                teamToken($lab, 'guarded', $name);
                teamToken($lab, 'undecided', $name);
            }
            accountLogin($browser, $actor);
            $browser->post('/team/members/role', ['teamId' => $lab->ids['teams'][$team] ?? $team, 'memberId' => $lab->ids['users'][$member] ?? $member, 'role' => $role], ACCOUNT_JSON);
            teamMembers($browser);
        });
    })->with([
        ['owner', 'granted', 'admin'], ['owner', 'granted', 'member'], ['owner', 'guarded', 'member'], ['owner', 'guarded', 'owner'], ['owner', 'undecided', 'admin'], ['owner', 'owner', 'member'],
        ['guarded', 'member', 'admin'], ['guarded', 'member', 'owner'], ['guarded', 'undecided', 'member'], ['guarded', 'sso', 'member'], ['member', 'granted', 'admin'], ['owner', 'strict', 'admin'], ['owner', 'x', 'admin'],
        ['owner', 'member', 'king'], ['owner', '', ''], ['owner', 'undecided', 'admin', 'garage'], ['owner', 'undecided', 'owner', 'garage'], ['owner', 'strict', 'member', 'strict'], ['owner', 'member', 'admin', ''],
        ['root', 'root', 'admin', '0'], ['root', 'root', 'owner', '0'],
    ]);

    it('leaves', function (string $actor, string $member, string $team = 'bakery') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($actor, $member, $team) {
            teamToken($lab, 'member', 'bakery');
            teamToken($lab, 'member', 'garage');
            DB::table('users')->where('id', $lab->ids['users']['member'])->update(['current_team_id' => $lab->ids['teams']['bakery']]);
            accountLogin($browser, $actor);
            $browser->post('/team/members/remove', ['teamId' => $lab->ids['teams'][$team] ?? $team, 'memberId' => $lab->ids['users'][$member] ?? $member], ACCOUNT_JSON);
            teamMembers($browser);
        });
    })->with([['owner', 'member'], ['owner', 'undecided'], ['owner', 'owner'], ['guarded', 'member'], ['guarded', 'undecided'], ['member', 'granted'], ['owner', 'strict'], ['owner', 'undecided', 'garage'], ['owner', 'strict', 'strict'], ['root', 'root', '0'], ['owner', '']]);

    it('gets access', function (string $actor, string $member, mixed $grants, string $team = 'bakery') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($actor, $member, $grants, $team) {
            accountLogin($browser, $actor);
            $headers = ['Content-Type' => 'application/json', ...ACCOUNT_JSON];
            $browser->post('/team/members/access', ['teamId' => $lab->ids['teams'][$team], 'memberId' => $lab->ids['users'][$member], 'grants' => $grants], $headers);
            $browser->post('/team/members/invitation-access', ['teamId' => $lab->ids['teams'][$team], 'grants' => $grants], $headers);
            teamMembers($browser);
        });
    })->with([
        'rows' => ['owner', 'member', [['targets' => ['team'], 'levels' => ['Read' => true, 'Deploy' => '1', 'Root' => false]], ['targets' => ['project:project-shop', 'environment:env-staging', 'resource:app-shop', 'resource:postgres-shop'], 'levels' => ['Write' => true]]]],
        'replaced' => ['guarded', 'granted', [['targets' => 'team', 'levels' => ['Root' => true]]]],
        'none' => ['owner', 'granted', []],
        'missing' => ['owner', 'member', null],
        'not a list' => ['owner', 'member', 'x'],
        'nothing chosen' => ['owner', 'member', [['targets' => [], 'levels' => []], ['targets' => ['project:project-cars'], 'levels' => ['Read' => true]], 'x', ['targets' => ['team', 'team'], 'levels' => ['Nope' => true]]]],
        'an admin' => ['owner', 'guarded', [['targets' => ['team'], 'levels' => ['Read' => true]]]],
        'by a member' => ['member', 'granted', [['targets' => ['team'], 'levels' => ['Root' => true]]]],
        'foreign member' => ['owner', 'strict', [['targets' => ['team'], 'levels' => ['Root' => true]]]],
        'other team' => ['owner', 'undecided', [['targets' => ['project:project-cars'], 'levels' => ['Read' => true]]], 'garage'],
        'foreign team' => ['owner', 'strict', [['targets' => ['team'], 'levels' => ['Root' => true]]], 'strict'],
    ]);

    it('needs a confirmed membership for every action', function (string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($path) {
            $runtime = $browser->runtime;
            $browser->on('php')->get('/login?ui=svelte');
            $browser->on($runtime)->post($path, ['teamId' => $lab->ids['teams']['bakery']], ACCOUNT_JSON);
            $browser->login('granted');
            $browser->post($path, ['teamId' => $lab->ids['teams']['bakery'], 'memberId' => $lab->ids['users']['member'], 'role' => 'admin', 'email' => 'a@example.com', 'grants' => []], ACCOUNT_JSON);
        });
    })->with(['/team', '/team/members/role', '/team/members/remove', '/team/members/access', '/team/members/invitation-access', '/team/members/invitations', '/team/members/invitations/revoke', '/team/admin/users/delete', '/team/danger/refresh', '/team/danger/delete']);
});

describe('account team invitations', function () {
    it('are made', function (string $actor, array $form, ?Closure $prepare = null, string $team = 'bakery') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($actor, $form, $prepare, $team) {
            $browser->random(['uuid', 'link', 'invitation_uuid', 'token', 'password']);
            $prepare && $prepare($lab);
            accountLogin($browser, $actor);
            $reply = $browser->post('/team/members/invitations', ['teamId' => $lab->ids['teams'][$team], ...$form], ACCOUNT_JSON);
            teamMembers($browser);
            $invitation = DB::table('team_invitations')->where('email', strtolower(trim($form['email'] ?? '')))->where('uuid', 'not like', 'invitation-%')->first();
            if ($invitation === null) {
                return;
            }
            $link = Crypt::decryptString($invitation->link);
            parse_str((string) parse_url($link, PHP_URL_QUERY), $query);
            if (str_contains($link, '/auth/link')) {
                [$email, $uuid, $password] = explode('@@@', Crypt::decryptString($query['token']));
                expect([$email, $uuid, strlen($password)])->toBe([$invitation->email, $invitation->uuid, 32])
                    ->and(password_verify($password, DB::table('users')->where('email', $email)->value('password')))->toBeTrue();
                $browser->log[] = ['link' => strtok($link, '?')];
            } else {
                $browser->log[] = ['link' => str_replace($invitation->uuid, 'UUID', strtok($link, '?')), 'token' => strlen($query['token'] ?? '')];
            }
        });
    })->with([
        'new account' => ['owner', ['email' => 'New.Person@Example.com', 'role' => 'member', 'via' => 'link', 'access' => [['scope' => 'team', 'levels' => ['read']], ['scope' => 'project', 'uuid' => 'project-shop', 'levels' => ['write', 'x']]]]],
        'known account' => ['owner', ['email' => 'strict@coolify.test', 'role' => 'admin']],
        'owner by owner' => ['owner', ['email' => 'strict@coolify.test', 'role' => 'owner']],
        'owner by admin' => ['guarded', ['email' => 'strict@coolify.test', 'role' => 'owner']],
        'by member' => ['member', ['email' => 'strict@coolify.test', 'role' => 'member']],
        'member already' => ['owner', ['email' => 'member@coolify.test', 'role' => 'member']],
        'without values' => ['owner', []],
        'bad values' => ['owner', ['email' => 'x', 'role' => 'king']],
        'foreign project' => ['owner', ['email' => 'a@example.com', 'role' => 'member', 'access' => [['scope' => 'project', 'uuid' => 'project-cars', 'levels' => ['read']]]]],
        'no levels' => ['owner', ['email' => 'a@example.com', 'role' => 'member', 'access' => [['scope' => 'team', 'levels' => []]]]],
        'no access' => ['owner', ['email' => 'a@example.com', 'role' => 'member']],
        'pending' => ['owner', ['email' => 'guest@example.com', 'role' => 'member'], fn (LaravelGoWebLab $lab) => teamInvitation($lab)],
        'expired' => ['owner', ['email' => 'forced@coolify.test', 'role' => 'member', 'access' => [['scope' => 'team', 'levels' => ['read']]]], function (LaravelGoWebLab $lab) {
            DB::table('team_user')->where('user_id', $lab->ids['users']['forced'])->delete();
            DB::table('users')->where('id', $lab->ids['users']['forced'])->update(['email_verified_at' => null]);
            teamInvitation($lab, ['email' => 'forced@coolify.test', 'created_at' => now()->subDays(4)]);
        }],
        'unused account' => ['owner', ['email' => 'forced@coolify.test', 'role' => 'admin'], function (LaravelGoWebLab $lab) {
            DB::table('team_user')->where('user_id', $lab->ids['users']['forced'])->delete();
            DB::table('users')->where('id', $lab->ids['users']['forced'])->update(['email_verified_at' => null]);
        }],
        'account of another invitation' => ['owner', ['email' => 'forced@coolify.test', 'role' => 'admin'], function (LaravelGoWebLab $lab) {
            DB::table('team_user')->where('user_id', $lab->ids['users']['forced'])->delete();
            DB::table('users')->where('id', $lab->ids['users']['forced'])->update(['email_verified_at' => null, 'created_by_invitation' => true]);
            teamInvitation($lab, ['email' => 'forced@coolify.test', 'team_id' => $lab->ids['teams']['garage']]);
        }],
        'without email settings' => ['owner', ['email' => 'strict@coolify.test', 'role' => 'admin', 'via' => 'email']],
        'other team' => ['owner', ['email' => 'strict@coolify.test', 'role' => 'admin'], null, 'garage'],
        'foreign team' => ['owner', ['email' => 'owner@coolify.test', 'role' => 'admin'], null, 'strict'],
    ]);

    it('are sent', function (int $status) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($status) {
            $browser->random(['uuid', 'link', 'invitation_uuid', 'html']);
            DB::table('instance_settings')->update(['resend_enabled' => true, 'resend_api_key' => Crypt::encryptString('re_1'), 'smtp_from_address' => Crypt::encryptString('coolify@example.com'), 'smtp_from_name' => Crypt::encryptString('Coolify')]);
            $browser->login();
            $browser->outside(http: [['match' => 'api.resend.com', 'status' => $status, 'headers' => ['Content-Type' => 'application/json'], 'body' => $status === 200 ? '{"id":"1"}' : '{"message":"No","name":"error","statusCode":422}']]);
            $reply = $browser->post('/team/members/invitations', ['teamId' => $lab->ids['teams']['bakery'], 'email' => 'strict@coolify.test', 'role' => 'admin', 'via' => 'email'], ACCOUNT_JSON);
            expect($reply->body)->toContain($status === 200 ? 'Invitation sent via email.' : 'No');
        });
    })->with([200, 422]);

    it('are revoked', function (string $actor, string $which, string $team = 'bakery') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($actor, $which, $team) {
            DB::table('team_user')->where('user_id', $lab->ids['users']['forced'])->delete();
            DB::table('users')->where('id', $lab->ids['users']['forced'])->update(['email_verified_at' => null]);
            $ids = ['unused' => teamInvitation($lab, ['email' => 'forced@coolify.test']), 'known' => teamInvitation($lab, ['email' => 'strict@coolify.test']), 'foreign' => teamInvitation($lab, ['team_id' => $lab->ids['teams']['strict']])];
            accountLogin($browser, $actor);
            $browser->post('/team/members/invitations/revoke', ['teamId' => $lab->ids['teams'][$team], 'invitationId' => $ids[$which] ?? $which], ACCOUNT_JSON);
        });
    })->with([['owner', 'unused'], ['owner', 'known'], ['guarded', 'known'], ['member', 'known'], ['owner', 'foreign'], ['owner', 'x'], ['owner', ''], ['owner', 'foreign', 'strict']]);
});

describe('account team deletion', function () {
    it('deletes a user of the instance', function (string $actor, string $user, ?Closure $prepare = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($actor, $user, $prepare) {
            $prepare && $prepare($lab);
            teamToken($lab, 'member', 'bakery');
            teamEvents($lab);
            DB::table('audit_events')->insert(['team_id' => $lab->ids['teams']['bakery'], 'event' => 'ui.team_member.removed', 'source' => 'ui', 'action' => 'removed', 'level' => 'info', 'actor_type' => 'user', 'actor_id' => $lab->ids['users']['owner'], 'actor_name' => 'owner', 'resource_name' => 'Member',
                'description' => 'Member Removed', 'metadata' => json_encode(['member_id' => $lab->ids['users']['member'], 'member_name' => 'member', 'list' => ['MEMBER@coolify.test', 'x']]), 'created_at' => '2026-02-02 02:02:02']);
            accountLogin($browser, $actor);
            $form = ['id' => $lab->ids['users'][$user] ?? $user];
            $browser->post('/team/admin/users/delete', [...$form, 'password' => 'wrong'], ACCOUNT_JSON);
            $browser->post('/team/admin/users/delete', [...$form, 'password' => LARAVEL_GO_WEB_PASSWORD], ACCOUNT_JSON);
        });
    })->with([
        ['root', 'member'], ['root', 'new'], ['root', 'root'], ['root', '9999'], ['root', ''], ['root', 'x'], ['owner', 'member'],
        'without the second question' => ['root', 'sso', fn () => DB::table('instance_settings')->update(['disable_two_step_confirmation' => true])],
        'the only owner' => ['root', 'owner', fn (LaravelGoWebLab $lab) => DB::table('team_user')->where('team_id', $lab->ids['teams']['bakery'])->whereIn('user_id', [$lab->ids['users']['undecided'], $lab->ids['users']['forced'], $lab->ids['users']['guarded'], $lab->ids['users']['sso']])->delete()],
        'a higher role' => ['member', 'undecided', function (LaravelGoWebLab $lab) {
            DB::table('team_user')->insert([['team_id' => 0, 'user_id' => $lab->ids['users']['member'], 'role' => 'admin'], ['team_id' => 0, 'user_id' => $lab->ids['users']['undecided'], 'role' => 'owner']]);
            DB::table('users')->where('id', $lab->ids['users']['member'])->update(['current_team_id' => 0]);
        }],
    ]);

    it('deletes the team', function (string $actor, string $team, ?Closure $prepare = null, ?string $session = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($actor, $team, $prepare, $session) {
            $prepare && $prepare($lab);
            $id = $lab->ids['teams'][$team] ?? $team;
            DB::table('users')->where('id', $lab->ids['users']['member'])->update(['current_team_id' => $lab->ids['teams']['bakery']]);
            (new LaravelGoWebBrowser($lab, $browser->runtime))->login('member');
            accountLogin($browser, $actor);
            if ($session) {
                $browser->post('/shell/team', ['team_id' => $lab->ids['teams'][$session]], ['X-Inertia' => 'true']);
            }
            $browser->visit('/team/danger');
            $browser->post('/team/danger/refresh', ['teamId' => $id], [...TEAM_PAGE, 'Referer' => LaravelGoWebLab::ORIGIN.'/team/danger?ui=svelte&a=1']);
            $browser->post('/team/danger/delete', ['teamId' => $id], ACCOUNT_JSON);
            if ($team !== '0') {
                $browser->visit('/team');
            }
        });
    })->with(function () {
        $empty = function (LaravelGoWebLab $lab): void {
            $id = $lab->ids['teams']['bakery'];
            DB::table('servers')->where('team_id', $id)->delete();
            DB::table('applications')->delete();
            DB::table('projects')->where('team_id', $id)->delete();
        };

        return [
            'with resources' => ['owner', 'bakery'],
            'with a running application' => ['owner', 'bakery', fn () => DB::table('applications')->update(['status' => 'running:healthy'])],
            'without resources' => ['owner', 'bakery', $empty],
            'with two other teams' => ['owner', 'bakery', function (LaravelGoWebLab $lab) use ($empty) {
                $empty($lab);
                DB::table('team_user')->insert(['team_id' => $lab->ids['teams']['new'], 'user_id' => $lab->ids['users']['owner'], 'role' => 'member']);
            }],
            'from another session team' => ['owner', 'bakery', $empty, 'garage'],
            'with a source' => ['owner', 'bakery', function (LaravelGoWebLab $lab) use ($empty) {
                $empty($lab);
                DB::table('github_apps')->insert(['uuid' => 'source-1', 'name' => 'A', 'api_url' => 'x', 'html_url' => 'x', 'team_id' => $lab->ids['teams']['bakery']]);
                DB::table('github_apps')->insert(['uuid' => 'source-2', 'name' => 'B', 'api_url' => 'x', 'html_url' => 'x', 'team_id' => $lab->ids['teams']['bakery'], 'is_system_wide' => true]);
            }],
            'with a subscription' => ['owner', 'bakery', function (LaravelGoWebLab $lab) use ($empty) {
                $empty($lab);
                DB::table('subscriptions')->insert(['team_id' => $lab->ids['teams']['bakery']]);
            }],
            'the root team' => ['root', '0'],
            'by an admin' => ['owner', 'garage'],
            'by a member' => ['member', 'bakery'],
            'foreign' => ['owner', 'strict'],
            'no team' => ['owner', ''],
        ];
    });
});
