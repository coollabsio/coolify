<?php

use Illuminate\Support\Facades\DB;
use Pusher\Pusher;

/** The live updates of the pages. The PHP server of the lab has no broadcaster, so the cases state the rules of routes/channels.php. */
function realtimeAuth(LaravelGoWebBrowser $browser, string $channel, string $socket = '123.456'): LaravelGoWebReply
{
    // Laravel Echo sends no CSRF token when the page has none.
    return $browser->send('POST', '/broadcasting/auth', ['socket_id' => $socket, 'channel_name' => $channel], ['Accept' => 'application/json', 'X-Requested-With' => 'XMLHttpRequest']);
}

describe('private channels', function () {
    it('open for the users who may read them', function (string $user, string $channel, bool $allowed, ?Closure $change = null) {
        inGo(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $channel, $allowed, $change) {
            DB::table('application_deployment_queues')->insert(['application_id' => DB::table('applications')->where('uuid', 'app-shop')->value('id'), 'deployment_uuid' => 'deployment-live', 'status' => 'in_progress', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
            $channel = preg_replace_callback('/<(\w+) (\w+)>/', fn (array $match): string => (string) $lab->ids[$match[1]][$match[2]], $channel);
            if ($user !== 'guest') {
                $browser->login($user);
            }
            $change && $change($lab);
            $reply = realtimeAuth($browser, $channel);
            expect($reply->status)->toBe($allowed ? 200 : 403, $reply->body);
            if ($allowed) {
                $data = json_encode(['user_id' => (string) $lab->ids['users'][$user]], JSON_THROW_ON_ERROR);
                expect($reply->body)->toBe((new Pusher('realtime-key', 'coolify', 'coolify'))->authorizeChannel($channel, '123.456', $data));
            } else {
                expect($reply->body)->not->toContain('realtime-key');
            }
        });
    })->with([
        'own team' => ['member', 'private-team.<teams bakery>', true], 'other own team' => ['owner', 'private-team.<teams garage>', true],
        'foreign team' => ['member', 'private-team.<teams garage>', false], 'root team' => ['owner', 'private-team.0', false], 'root team of root' => ['root', 'private-team.0', true],
        'foreign team of an instance admin' => ['root', 'private-team.<teams bakery>', false],
        'own user' => ['member', 'private-user.<users member>', true], 'foreign user' => ['member', 'private-user.<users owner>', false],
        'deployment' => ['member', 'private-deployment.deployment-live', true], 'granted deployment' => ['granted', 'private-deployment.deployment-live', true],
        'deployment outside the grants' => ['granted', 'private-deployment.deployment-live', false, fn (LaravelGoWebLab $lab) => DB::table('team_user')->where('user_id', $lab->ids['users']['granted'])->update(['access' => json_encode([['scope' => 'project', 'uuid' => 'project-blog', 'levels' => ['read']]])])],
        'foreign deployment' => ['root', 'private-deployment.deployment-live', false], 'unknown deployment' => ['owner', 'private-deployment.nothing', false],
        'guest' => ['guest', 'private-team.<teams bakery>', false], 'public' => ['owner', 'team.<teams bakery>', false], 'presence' => ['owner', 'presence-team.<teams bakery>', false],
        'other text' => ['owner', "private-team.<teams bakery>\nx", false], 'no channel' => ['owner', '', false],
        'team that needs two-factor authentication' => ['owner', 'private-team.<teams garage>', false, fn (LaravelGoWebLab $lab) => DB::table('teams')->where('id', $lab->ids['teams']['garage'])->update(['is_two_factor_required' => true])],
    ]);

    it('sign only the ID of a connection', function (string $socket) {
        inGo(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($socket) {
            $browser->login('member');
            $reply = realtimeAuth($browser, 'private-team.'.$lab->ids['teams']['bakery'], $socket);
            expect($reply->status)->toBe(403)->and($reply->body)->not->toContain('realtime-key');
        });
    })->with(['', '1', '1.2:x', "1.2\nx", "POST\n/apps/coolify/events\n1.2"]);
});
