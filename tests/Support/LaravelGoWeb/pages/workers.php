<?php

use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWorkers;

describe('workers page', function () {
    it('shows the nodes and queues to an instance admin', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $workers = fn (LaravelGoWebReply $reply): array => json_decode(json_encode($reply->page()->props->workers), true);
            $browser->onlyRefusals(false)->login('root');
            expect($workers($browser->visit('/settings/workers')))->toBe(LaravelGoWorkers::nothing());

            LaravelGoWorkers::fill();
            expect($workers($browser->visit('/settings/workers')))->toBe(LaravelGoWorkers::expected())
                ->and($workers($browser->get('/settings/workers?ui=svelte')))->toBe(LaravelGoWorkers::expected());

            // The page reads only this prop again.
            $again = $browser->visit('/settings/workers', ['X-Inertia-Partial-Component' => 'Settings/Workers', 'X-Inertia-Partial-Data' => 'workers']);
            expect($workers($again))->toBe(LaravelGoWorkers::expected())
                ->and($again->page()->props)->not->toHaveProperty('title');
        });
    });

    it('is only for instance admins', function (string $user, ?string $rootRole = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $rootRole) {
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

    it('fails when Redis cannot give the queues', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->onlyRefusals()->login('root');
            LaravelGoWorkers::breakQueues();
            expect($browser->visit('/settings/workers')->status)->toBe(500);
        });
    });
});
