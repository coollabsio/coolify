<?php

use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWorkers;

function changeFailedJob(LaravelGoWebBrowser $browser, string $method, string $path, array $data = []): LaravelGoWebReply
{
    return $browser->send($method, $path, $data, ['X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP'] ?? ''), 'Accept' => 'application/json', 'Content-Type' => 'application/json']);
}

describe('workers page', function () {
    it('shows the nodes and queues to an instance admin', function () {
        inGo(function (LaravelGoWebBrowser $browser) {
            $workers = fn (LaravelGoWebReply $reply): array => json_decode(json_encode($reply->page()->props->workers), true);
            $browser->onlyRefusals(false)->login('root');
            expect($workers($browser->visit('/settings/workers')))->toBe(LaravelGoWorkers::nothing());

            LaravelGoWorkers::fill();
            expect($workers($browser->visit('/settings/workers')))->toBe(LaravelGoWorkers::expected())
                ->and($workers($browser->get('/settings/workers?ui=svelte')))->toBe(LaravelGoWorkers::expected());

            LaravelGoWorkers::fail();
            expect(json_decode(json_encode($browser->visit('/settings/workers')->page()->props->failedJobs), true))->toBe(LaravelGoWorkers::failed());

            // The page reads only this prop again.
            $again = $browser->visit('/settings/workers', ['X-Inertia-Partial-Component' => 'Settings/Workers', 'X-Inertia-Partial-Data' => 'workers']);
            expect($workers($again))->toBe(LaravelGoWorkers::expected())
                ->and($again->page()->props)->not->toHaveProperty('title');
        });
    });

    it('is only for instance admins', function (string $user, ?string $rootRole = null) {
        inGo(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $rootRole) {
            LaravelGoWorkers::fill();
            if ($rootRole !== null) {
                $id = $lab->ids['users'][$user];
                DB::table('team_user')->insert(['team_id' => 0, 'user_id' => $id, 'role' => $rootRole]);
                DB::table('users')->where('id', $id)->update(['current_team_id' => 0]);
            }
            if ($user !== 'guest') {
                $browser->login($user);
            } else {
                $browser->onlyRefusals();
            }
            foreach ([$browser->get('/settings/workers?ui=svelte'), $browser->visit('/settings/workers')] as $reply) {
                expect($reply->status)->toBe(302)
                    ->and(strtok($reply->location(), '?'))->toBe($user === 'guest' ? LaravelGoWebLab::ORIGIN.'/login' : LaravelGoWebLab::ORIGIN)
                    ->and($reply->body)->not->toContain('node-a');
            }
        });
    })->with(['owner of another team' => ['owner'], 'admin of another team' => ['guarded'], 'member' => ['member'], 'member of the root team' => ['member', 'member'], 'guest' => ['guest']]);

    it('gives the details of a failed job only to an instance admin', function () {
        inGo(function (LaravelGoWebBrowser $browser) {
            LaravelGoWorkers::fail();
            $path = '/settings/workers/failed-jobs';
            $browser->login('root');
            foreach (LaravelGoWorkers::details() as $uuid => $details) {
                expect(json_decode($browser->get("$path/$uuid", ['Accept' => 'application/json'])->body, true))->toBe($details);
            }
            expect($browser->get("$path/missing", ['Accept' => 'application/json'])->status)->toBe(404);
        });
        inGo(function (LaravelGoWebBrowser $browser) {
            [$php] = LaravelGoWorkers::fail();
            $browser->onlyRefusals()->login('owner');
            $reply = $browser->get("/settings/workers/failed-jobs/$php", ['Accept' => 'application/json']);
            expect($reply->status)->toBe(403)->and($reply->body)->not->toContain('RuntimeException');
        });
    });

    it('retries and deletes failed jobs', function () {
        inGo(function (LaravelGoWebBrowser $browser) {
            [$php, $go, $broken] = LaravelGoWorkers::fail();
            $path = '/settings/workers/failed-jobs';
            $browser->login('root');
            expect(changeFailedJob($browser, 'POST', "$path/$php/retry")->status)->toBe(200)
                ->and(changeFailedJob($browser, 'DELETE', "$path/$go")->status)->toBe(200)
                ->and(changeFailedJob($browser, 'POST', "$path/$php/retry")->status)->toBe(404)
                ->and(changeFailedJob($browser, 'DELETE', "$path/$go")->status)->toBe(404)
                ->and(DB::table('failed_jobs')->pluck('uuid')->all())->toBe([$broken]);
        });
    });

    it('lets nobody else change failed jobs', function (string $user) {
        inGo(function (LaravelGoWebBrowser $browser) use ($user) {
            [$php] = LaravelGoWorkers::fail();
            $browser->login($user);
            expect(changeFailedJob($browser, 'POST', "/settings/workers/failed-jobs/$php/retry")->status)->toBe(403)
                ->and(changeFailedJob($browser, 'DELETE', "/settings/workers/failed-jobs/$php")->status)->toBe(403)
                ->and(DB::table('failed_jobs')->count())->toBe(3);
        });
    })->with(['owner', 'member']);

    it('pauses and continues a worker', function () {
        inGo(function (LaravelGoWebBrowser $browser) {
            LaravelGoWorkers::fill();
            $browser->login('root');
            expect(changeFailedJob($browser, 'POST', '/settings/workers/node-b/pause')->status)->toBe(200)
                ->and(LaravelGoWorkers::paused())->toBe(['node-b'])
                ->and(changeFailedJob($browser, 'POST', '/settings/workers/node-b/continue')->status)->toBe(200)
                ->and(LaravelGoWorkers::paused())->toBe([])
                ->and(changeFailedJob($browser, 'POST', '/settings/workers/missing/pause')->status)->toBe(404)
                ->and(LaravelGoWorkers::paused())->toBe([]);
        });
    });

    it('lets nobody else pause a worker', function (string $user) {
        inGo(function (LaravelGoWebBrowser $browser) use ($user) {
            LaravelGoWorkers::fill();
            $browser->login($user);
            expect(changeFailedJob($browser, 'POST', '/settings/workers/node-b/pause')->status)->toBe(403)
                ->and(LaravelGoWorkers::paused())->toBe([]);
        });
    })->with(['owner', 'member']);

    it('changes the slots of a worker', function () {
        inGo(function (LaravelGoWebBrowser $browser) {
            LaravelGoWorkers::fill();
            $browser->login('root');
            $change = fn (array $data, string $host = 'node-a'): int => changeFailedJob($browser, 'POST', "/settings/workers/{$host}/slots", $data)->status;
            expect($change(['pool' => 'default', 'slots' => 7]))->toBe(200)
                ->and(LaravelGoWorkers::slots())->toBe(['default' => '7'])
                ->and($change(['pool' => 'default', 'slots' => 0]))->toBe(422)
                ->and($change(['pool' => 'missing', 'slots' => 7]))->toBe(404)
                ->and($change(['pool' => 'default', 'slots' => 7], 'missing'))->toBe(404)
                ->and($change(['pool' => 'default', 'slots' => null]))->toBe(200)
                ->and(LaravelGoWorkers::slots())->toBe([]);
        });
    });

    it('lets nobody else change the slots of a worker', function (string $user) {
        inGo(function (LaravelGoWebBrowser $browser) use ($user) {
            LaravelGoWorkers::fill();
            $browser->login($user);
            expect(changeFailedJob($browser, 'POST', '/settings/workers/node-a/slots', ['pool' => 'default', 'slots' => 7])->status)->toBe(403)
                ->and(LaravelGoWorkers::slots())->toBe([]);
        });
    })->with(['owner', 'member']);

    it('fails when Redis cannot give the queues', function () {
        inGo(function (LaravelGoWebBrowser $browser) {
            $browser->onlyRefusals()->login('root');
            LaravelGoWorkers::breakQueues();
            expect($browser->visit('/settings/workers')->status)->toBe(500);
        });
    });
});
