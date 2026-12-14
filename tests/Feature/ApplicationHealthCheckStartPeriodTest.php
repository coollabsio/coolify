<?php

use App\Models\Server;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Carbon;
use Tests\Golden\Support\GoldenHarness;

uses(RefreshDatabase::class);

/**
 * A deployment waits for the health check as Docker runs it: Docker reports "starting" until a check passes,
 * does not count failed checks in the start period, and a passed check ends the start period
 * (https://github.com/coollabsio/coolify/issues/2332). Each case runs the real deployment job through the
 * golden harness, with the Dockerfile fixture, a start period of 60 s, an interval and a timeout of 5 s, and
 * 3 retries: Docker needs at most 60 + (3 retries + 1 check that started in the start period) * (5 + 5) = 100 s.
 */
beforeEach(function () {
    Server::flushIdentityMap();
});

/**
 * @param  list<string>  $statuses  the health status that each docker inspect returns, in turn
 * @return array{error: ?string, checks: int, seconds: int}
 */
function deployWithHealthStatuses(string $user, array $statuses, int $inspectSeconds = 0): array
{
    $fixture = GoldenHarness::load(GoldenHarness::fixtureDirectory('applications').'/dockerfile.yaml', $user === 'root' ? null : 'non-root');
    $fixture['sleeps_move_time'] = true;
    $fixture['application'] = [
        ...$fixture['application'],
        'health_check_start_period' => 60,
        'health_check_interval' => 5,
        'health_check_timeout' => 5,
        'health_check_retries' => 3,
    ];
    $fixture['server_replies'] = collect($fixture['server_replies'])
        ->reject(fn (array $reply) => $reply['match'] === 'State.Health.Status')
        ->push([
            'match' => 'State.Health.Status',
            'stdout' => array_map(fn (string $status) => "\"{$status}\"", $statuses),
            'duration' => $inspectSeconds,
        ])
        ->values()
        ->all();

    $result = GoldenHarness::run($fixture);
    $checks = collect($result['calls'])->filter(fn (array $call) => str_contains($call['script'] ?? '', 'State.Health.Status'));

    return [
        'error' => $result['error'],
        'checks' => $checks->count(),
        'seconds' => (int) Carbon::parse($fixture['now'])->diffInSeconds(now()),
    ];
}

dataset('server users', ['root', 'non-root' => 'ubuntu']);

it('finishes the deployment when the container becomes healthy early in the start period', function (string $user) {
    $deployment = deployWithHealthStatuses($user, ['starting', 'healthy']);

    expect($deployment['error'])->toBeNull()
        ->and($deployment['checks'])->toBe(2)
        ->and($deployment['seconds'])->toBeLessThan(60);
})->with('server users');

it('does not count the checks in the start period towards the retries', function (string $user) {
    // Docker reports "starting" for the whole start period (12 checks of 5 s), and the container becomes healthy after it.
    $deployment = deployWithHealthStatuses($user, [...array_fill(0, 14, 'starting'), 'healthy']);

    expect($deployment['error'])->toBeNull()
        ->and($deployment['checks'])->toBe(15);
})->with('server users');

it('fails the deployment as soon as Docker reports the container unhealthy', function (string $user) {
    $deployment = deployWithHealthStatuses($user, ['starting', 'unhealthy']);

    expect($deployment['error'])->toStartWith('failed: ')
        ->and($deployment['checks'])->toBe(2);
})->with('server users');

it('fails the deployment after the maximum wait when Docker keeps reporting starting', function (string $user) {
    $deployment = deployWithHealthStatuses($user, ['starting']);

    // A check at 0, 5, ..., 100 s.
    expect($deployment['error'])->toStartWith('failed: ')
        ->and($deployment['checks'])->toBe(21);
})->with('server users');

it('counts the time of the docker inspect calls in the maximum wait', function (string $user) {
    // Each check takes 2 s and then sleeps 5 s, so a check starts at 0, 7, ..., 98 s, and the last one ends at 100 s.
    $deployment = deployWithHealthStatuses($user, ['starting'], inspectSeconds: 2);

    expect($deployment['error'])->toStartWith('failed: ')
        ->and($deployment['checks'])->toBe(15);
})->with('server users');
