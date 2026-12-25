<?php

use Illuminate\Foundation\MaintenanceModeManager;
use Illuminate\Support\Facades\Artisan;

/** "artisan down" and "artisan up" with the Redis of both runtimes. */
function changeDowntime(string $command, array $options = []): void
{
    config(['app.maintenance' => ['driver' => 'cache', 'store' => 'redis']]);
    app()->forgetInstance(MaintenanceModeManager::class);
    expect(Artisan::call($command, $options))->toBe(0);
}

describe('maintenance mode', function () {
    it('answers each request', function (array $options) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($options) {
            $browser->get('/login?ui=svelte');
            changeDowntime('down', $options);
            if (! isset($options['--redirect'])) {
                $browser->onlyRefusals();
            }
            $browser->get('/projects?ui=svelte');
            $browser->visit('/projects');
            $browser->get('/projects', ['Accept' => 'application/json']);
            $browser->post('/login?ui=svelte', ['email' => 'nobody@example.com']);
            $browser->get('/other?ui=svelte');
            $browser->get('/api-is-no-path?ui=svelte');
        });
    })->with([
        'without options' => [[]],
        'with a status' => [['--status' => '404']],
        'with a redirect' => [['--redirect' => '/other']],
        'with a redirect to the start page' => [['--redirect' => '/']],
        'with a secret' => [['--secret' => 'let-me-in']],
    ]);

    it('says when to come back', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            changeDowntime('down', ['--retry' => '60', '--refresh' => '15']);
            $reply = $browser->onlyRefusals()->get('/projects', ['Accept' => 'application/json']);
            expect([$reply->header('Retry-After'), $reply->header('Refresh')])->toBe(['60', '15']);
        });
        inGo(function (LaravelGoWebBrowser $browser) {
            // PHP loses these headers of a Svelte page.
            changeDowntime('down', ['--retry' => '60']);
            expect($browser->get('/projects?ui=svelte')->header('Retry-After'))->toBe('60');
        });
    });

    it('lets a browser with the secret in', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->login('root');
            changeDowntime('down', ['--secret' => 'let-me-in']);
            expect($browser->visit('/projects')->status)->toBe(503);
            $reply = $browser->get('/let-me-in');
            expect($reply->status)->toBe(302)->and($browser->cookies)->toHaveKey('laravel_maintenance');
            expect($browser->visit('/projects')->status)->toBe(200);
            // Another secret ends the old cookies.
            changeDowntime('down', ['--secret' => 'another']);
            expect($browser->visit('/projects')->status)->toBe(503);
            changeDowntime('up');
            expect($browser->visit('/projects')->status)->toBe(200);
        });
    });

    it('accepts the cookie of the other runtime', function (string $first, string $second) {
        $lab = LaravelGoWebLab::get();
        $lab->reset();
        $browser = new LaravelGoWebBrowser($lab, $first);
        changeDowntime('down', ['--secret' => 'let-me-in']);
        $browser->get('/let-me-in');
        expect($browser->get('/login?ui=svelte')->status)->toBe(200)
            ->and($browser->on($second)->get('/login?ui=svelte')->status)->toBe(200);
        $browser->cookies['laravel_maintenance'] = rawurlencode(base64_encode(json_encode(['expires_at' => time() + 600, 'mac' => hash_hmac('sha256', (string) (time() + 600), 'guess')])));
        expect($browser->get('/login?ui=svelte')->status)->toBe(503);
    })->with([['php', 'go'], ['go', 'php']]);
});
