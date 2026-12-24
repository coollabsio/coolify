<?php

use App\Models\Application;
use App\Models\Server;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

foreach (['auth', 'account', 'account_team', 'account_profile'] as $page) {
    require_once __DIR__."/$page.php";
}

/** Rows of a deleted server of the team "New", which the account "new" owns alone. */
function gapsDeletedServer(LaravelGoWebLab $lab): void
{
    $team = $lab->ids['teams']['new'];
    DB::table('teams')->where('id', $team)->update(['show_boarding' => false]);
    $server = Server::factory()->create(['name' => 'Old node', 'ip' => '10.1.1.1', 'team_id' => $team]);
    DB::table('docker_cleanup_executions')->insert(['uuid' => 'cleanup-old', 'server_id' => $server->id, 'status' => 'success', 'created_at' => now(), 'updated_at' => now()]);
    DB::table('application_deployment_queues')->insert(['application_id' => '9999', 'deployment_uuid' => 'deployment-old', 'status' => 'queued', 'server_id' => $server->id, 'created_at' => now(), 'updated_at' => now()]);
    DB::table('servers')->where('id', $server->id)->update(['deleted_at' => now()]);
}

/** Gives a team only one member, who has the role. */
function gapsAlone(LaravelGoWebLab $lab, string $user, string $team, string $role): void
{
    DB::table('team_user')->where('user_id', $lab->ids['users'][$user])->orWhere('team_id', $lab->ids['teams'][$team])->delete();
    DB::table('team_user')->insert(['user_id' => $lab->ids['users'][$user], 'team_id' => $lab->ids['teams'][$team], 'role' => $role, 'created_at' => now(), 'updated_at' => now()]);
    DB::table('users')->where('id', $lab->ids['users'][$user])->update(['current_team_id' => $lab->ids['teams'][$team]]);
}

describe('gaps of account deletion', function () {
    it('deletes the own account with its teams', function (string $user, Closure $prepare, array $left) {
        $seen = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $prepare): array {
            $prepare($lab);
            accountLogin($browser, $user);
            $browser->send('DELETE', '/profile', ['password' => 'wrong'], [...profileToken($browser), ...ACCOUNT_JSON]);
            $reply = $browser->send('DELETE', '/profile', ['password' => LARAVEL_GO_WEB_PASSWORD], [...profileToken($browser), ...ACCOUNT_JSON]);

            return [$reply->status, DB::table('users')->where('email', "$user@coolify.test")->count(), DB::table('servers')->pluck('name')->sort()->values()->all()];
        });
        expect($seen)->toBe([200, 0, $left]);
    })->with([
        'deleted server in the team' => ['new', gapsDeletedServer(...), ['Foreign', 'Internal', 'Node 10', 'node 2']],
        // PHP deletes the team of a user who is no owner, and keeps its servers and projects without a team.
        'only member of a team with servers' => ['member', fn (LaravelGoWebLab $lab) => gapsAlone($lab, 'member', 'garage', 'member'), ['Foreign', 'Internal', 'Node 10', 'node 2']],
    ]);

    it('deletes a user of the instance with the resources of the teams', function (string $role, bool $external) {
        $seen = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($role, $external): array {
            gapsAlone($lab, 'member', 'bakery', $role);
            $app = Application::where('uuid', 'app-shop')->sole();
            $app->environment_variables()->create(['key' => 'API_KEY', 'value' => 'x', 'is_preview' => false]);
            DB::table('local_persistent_volumes')->insert(['uuid' => 'volume-1', 'name' => 'data', 'mount_path' => '/data', 'resource_id' => $app->id, 'resource_type' => $app->getMorphClass(), 'created_at' => now(), 'updated_at' => now()]);
            DB::table('tags')->insert(['uuid' => 'tag-1', 'name' => 'a', 'team_id' => $lab->ids['teams']['bakery']]);
            if ($external) {
                DB::table('services')->where('uuid', 'service-shop')->update(['server_id' => Server::where('name', 'Foreign')->value('id')]);
            }
            accountLogin($browser, 'root');
            $form = ['id' => $lab->ids['users']['member']];
            $browser->post('/team/admin/users/delete', [...$form, 'password' => 'wrong'], ACCOUNT_JSON);
            $reply = $browser->post('/team/admin/users/delete', [...$form, 'password' => LARAVEL_GO_WEB_PASSWORD], ACCOUNT_JSON);

            return [$reply->status, DB::table('users')->where('email', 'member@coolify.test')->count(), DB::table('servers')->pluck('name')->all(), DB::table('projects')->pluck('name')->all(),
                DB::table('applications')->count(), DB::table('standalone_postgresqls')->count()];
        });
        expect($seen)->toBe([200, 0, ['Foreign'], ['Cars'], 0, 0]);
    })->with([['owner', false], ['member', false], 'service on another server' => ['owner', true]]);
});

/** The first bytes of a picture, which are all that PHP reads for the size. */
function gapsPicture(string $format, int $width, int $height): string
{
    return match ($format) {
        'png' => "\x89PNG\r\n\x1a\n".pack('N', 13).'IHDR'.pack('NN', $width, $height)."\x08\x02\0\0\0".pack('N', 0),
        'gif' => 'GIF89a'.pack('vv', $width, $height)."\0\0\0;",
        'bmp' => 'BM'.pack('VvvV', 54, 0, 0, 54).pack('VVVvvVVVVVV', 40, $width, $height, 1, 24, 0, 0, 0, 0, 0, 0),
        'webp' => 'RIFF'.pack('V', 22).'WEBPVP8X'.pack('V', 10).str_repeat("\0", 4).substr(pack('V', $width - 1), 0, 3).substr(pack('V', $height - 1), 0, 3).str_repeat("\0", 8),
        'jpeg' => "\xff\xd8\xff\xe0".pack('n', 16)."JFIF\0\1\1\0\0\1\0\1\0\0\xff\xc0".pack('n', 11)."\x08".pack('nn', $height, $width)."\1\1\x11\0\xff\xd9",
        default => $format,
    };
}

const GAPS_UNCOMPRESSED = 'ImageMagick or GD is required to process profile pictures that were not compressed by the browser.';

describe('gaps of pictures', function () {
    it('answers a picture that the browser did not make small', function (string $path, string $answer, string $format, int $width = 0, int $height = 0) {
        $seen = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($format, $width, $height, $path): array {
            $browser->login();
            $browser->visit('/projects');
            accountUpload($browser, $path, ['teamId' => $lab->ids['teams']['bakery']], gapsPicture($format, $width, $height), 'a.jpg', str_ends_with($path, 'icon') ? 'icon' : 'avatar');

            return [json_encode($browser->log), DB::table('users')->whereNotNull('avatar_path')->count() + DB::table('teams')->whereNotNull('avatar_path')->count() + DB::table('projects')->where('icon_path', 'like', 'project-icons/%')->count()];
        });
        expect($seen[0])->toContain($answer)->and($seen[1])->toBe($answer === 'updated.' ? 1 : 0);
    })->with(['/profile/avatar', '/team/avatar', '/project/project-shop/icon'])->with([
        'png' => [GAPS_UNCOMPRESSED, 'png', 100, 100],
        'webp' => [GAPS_UNCOMPRESSED, 'webp', 300, 200],
        'large jpeg' => [GAPS_UNCOMPRESSED, 'jpeg', 257, 10],
        'small jpeg' => ['updated.', 'jpeg', 256, 256],
        'gif' => ['must be a file of type: jpg, jpeg, png, webp.', 'gif', 10, 10],
        'bmp' => ['must be a file of type: jpg, jpeg, png, webp.', 'bmp', 10, 10],
        'too wide' => ['has invalid image dimensions.', 'png', 6001, 1],
        'too high' => ['has invalid image dimensions.', 'webp', 1, 6001],
        'cut png' => ['must be an image.', "\x89PNG\r\n\x1a\n1234"],
        'cut jpeg' => ['has invalid image dimensions.', "\xff\xd8\xff\xe0"],
        'svg' => ['must be an image.', '<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"/>'],
    ]);
});

describe('gaps of the shell', function () {
    it('sends the feedback by email', function () {
        $seen = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab): array {
            $mail = instanceMail($lab);
            $browser->login();
            $reply = $browser->post('/shell/feedback', ['subject' => ' A <b> & "c" ', 'description' => "It does\nnot work `x` <i>"], ACCOUNT_JSON);
            $browser->log[] = ['mail' => $messages = $mail(1)];

            return [$reply->status, json_encode($messages, JSON_UNESCAPED_SLASHES)];
        });
        expect($seen[0])->toBe(200)->and($seen[1])->toContain('feedback@coollabs.io', 'owner@coolify.test', '[HELP]: ', '&lt;i&gt;');
    });

    it('sends the feedback through Resend', function (int $status, int $answer, int $times = 1) {
        $seen = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($status, $times): int {
            DB::table('instance_settings')->update(['resend_enabled' => true, 'resend_api_key' => Crypt::encryptString('re_1'), 'smtp_from_address' => Crypt::encryptString('coolify@example.com'), 'smtp_from_name' => Crypt::encryptString('Coolify')]);
            $browser->onlyRefusals($status !== 200)->login();
            $browser->outside(http: [['match' => 'api.resend.com', 'status' => $status, 'body' => $status === 200 ? ['id' => '1'] : ['message' => 'No <b>', 'name' => 'error', 'statusCode' => 422], ...($status === 200 ? [] : ['optional' => true])]]);
            for ($i = 0; $i < $times; $i++) {
                $reply = $browser->post('/shell/feedback', ['subject' => 'Help', 'description' => 'It does not work'], ACCOUNT_JSON);
            }

            return $reply->status;
        });
        expect($seen)->toBe($answer);
    })->with([[200, 200], [422, 500], 'limit' => [200, 429, 4]]);

    it('renders the entries of the changelog', function () {
        $path = base_path('changelogs/2026-01.json');
        is_dir(dirname($path)) || mkdir(dirname($path));
        $texts = [
            "# Title\n\n#### What's `new` & <b>É</b> @home_x\n\n- one **bold** and *thin* https://coolify.io/docs text\n- [link](https://a.example/x \"t\")\n\n1. a\n2. b",
            "```bash\ndocker ps --format '{{.ID}}' # <b>\n```\n\n    indented <i>\n\n~~~\nplain\n~~~",
            "| a | b |\n|---|---|\n| 1 | 2 |\n\n<details><summary>x</summary>\n\ntext\n\n</details>\n\n![logo](https://a.example/logo.png) [x](mailto:a@b.c)\n\n> quote\n\n---",
        ];
        file_put_contents($path, json_encode(['entries' => array_map(fn (int $i): array => ['tag_name' => "v4.0.$i", 'title' => "Entry $i", 'content' => $texts[$i], 'published_at' => '2026-01-0'.($i + 1).'T03:04:05.000000Z'], [1, 2, 0])]));
        try {
            $seen = inBothRuntimes(function (LaravelGoWebBrowser $browser): array {
                $browser->login();

                return json_decode($browser->get('/shell/whats-new', ACCOUNT_JSON)->body)->entries;
            });
        } finally {
            unlink($path);
        }
        expect($seen)->toHaveCount(3)->and(implode(array_column($seen, 'content_html')))->toContain('docker ps', '| a | b |', '<blockquote>');
    });
});
