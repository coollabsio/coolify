<?php

use App\Actions\Database\StopDatabase;
use App\Livewire\Help;
use App\Livewire\Project\Database\Heading as DatabaseHeading;
use App\Livewire\Server\Sentinel as ServerSentinel;
use App\Livewire\Upgrade;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Queue\CallQueuedClosure;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Mail;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Queue;
use Illuminate\Testing\TestResponse;
use Livewire\Livewire;
use Lorisleiva\Actions\Decorators\JobDecorator;
use Symfony\Component\HttpKernel\Exception\HttpException;
use Tests\Support\FakeGoWorkersRedis;

/*
 * Runs the authorization matrix in tests/Fixtures/authz/matrix.yaml: one test for each cell
 * (operation, actor). The YAML file explains the format. This file is the adapter of the current
 * stack: it builds the fixture, signs in the actors, and maps UI action keys to Livewire components.
 */

require_once __DIR__.'/../Support/AuthorizationMatrix.php';

uses(RefreshDatabase::class);

dataset('authorization matrix cells', function () {
    foreach (authzMatrix()['operations'] as $index => $operation) {
        foreach ($operation['expect'] as $actor => $expected) {
            yield "{$operation['operation']} | {$actor}" => [$index, $actor, (string) $expected];
        }
    }
});

beforeEach(function () {
    config([
        'cache.default' => 'array',
        'session.driver' => 'array',
        'app.maintenance.store' => 'array',
    ]);
    Cache::flush();
    Server::flushIdentityMap();
    InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(['id' => 0], ['is_api_enabled' => true]));

    Queue::fake();
    Bus::fake();
    Notification::fake();
    Mail::fake();
    Http::fake();
    fakeRemoteProcesses([]);
    FakeGoWorkersRedis::use([['id' => 'matrix', 'host' => 'matrix-worker', 'version' => '1', 'state' => 'running', 'scheduler' => false, 'started_at' => 1, 'seen_at' => 1, 'pools' => [], 'jobs' => []]]);
});

it('gives the expected result', function (int $index, string $actorName, string $expected) {
    $operation = authzMatrix()['operations'][$index];
    if ($operation['instance']['transactional_email'] ?? false) {
        InstanceSettings::find(0)->forceFill(['smtp_enabled' => true, 'smtp_host' => 'smtp.matrix.invalid', 'smtp_port' => 587, 'smtp_from_address' => 'coolify@matrix.invalid', 'smtp_from_name' => 'Coolify'])->save();
    }
    $world = authzMatrixBuildFixture(authzMatrix()['fixture']);
    $actor = authzMatrixActor($actorName, $world);

    [$verb, $target] = explode(' ', $operation['operation'], 2);
    $body = authzMatrixBody($operation['body'] ?? [], $actor);
    $actual = match (true) {
        $verb === 'ui' => authzMatrixRunUiAction($target, $actor, $world),
        str_starts_with($target, '/api/') => authzMatrixResult(authzMatrixSendApi($verb, authzMatrixPath($target, $world), $body, $actor), $operation, 'api'),
        default => authzMatrixResult(authzMatrixSendPage($verb, authzMatrixPath($target, $world), $body, $actor), $operation, 'page'),
    };

    expect($actual)->toBe($expected);
})->with('authorization matrix cells');

/**
 * @param  array<string, mixed>  $body
 * @param  array{user: ?User, team: ?Team, token: ?string}  $actor
 */
function authzMatrixSendApi(string $method, string $path, array $body, array $actor): TestResponse
{
    $request = test();
    if ($actor['token'] !== null) {
        $request = $request->withToken($actor['token']);
    }

    return $request->json($method, $path, $body);
}

/**
 * @param  array<string, mixed>  $body
 * @param  array{user: ?User, team: ?Team, token: ?string}  $actor
 */
function authzMatrixSendPage(string $method, string $path, array $body, array $actor): TestResponse
{
    if ($actor['user'] !== null) {
        test()->actingAs($actor['user']);
        session(['currentTeam' => $actor['team']]);
    }

    return test()->call($method, $path, $body);
}

/**
 * Maps a response to a result of the matrix. A page that sends a signed-in user to the dashboard refused the user.
 *
 * @param  array<string, mixed>  $operation
 */
function authzMatrixResult(TestResponse $response, array $operation, string $kind): string
{
    return authzMatrixOutcome($response->getStatusCode(), $response->isRedirect() ? $response->headers->get('Location') : null, (string) $response->getContent(), $operation, $kind);
}

/**
 * The adapter for UI actions: for each key, the action on the component that the page shows, and the check
 * that the effect happened. A refused action either throws (403/404) or shows an error and has no effect (403).
 *
 * @param  array{user: ?User, team: ?Team, token: ?string}  $actor
 * @param  array<string, mixed>  $world
 */
function authzMatrixRunUiAction(string $key, array $actor, array $world): string
{
    [$run, $effectHappened] = match ($key) {
        'instance.upgrade' => [
            fn () => Livewire::test(Upgrade::class)->call('upgrade'),
            fn (): bool => Bus::dispatchedAfterResponse(CallQueuedClosure::class)->isNotEmpty(),
        ],
        'help.send-feedback' => [
            fn () => Livewire::test(Help::class)->set('subject', 'Matrix subject')->set('description', 'Matrix feedback description')->call('submit'),
            fn (): bool => Http::recorded()->isNotEmpty(),
        ],
        'server.sentinel.toggle-build-server' => [
            function () use ($world) {
                $world['server']->settings->forceFill(['server_role' => 'build', 'is_build_server' => true])->saveQuietly();
                // The component refuses in mount(); without this, Livewire renders the refusal as a 403 page.
                test()->withoutExceptionHandling();
                Livewire::test(ServerSentinel::class, ['server' => $world['server']->fresh()])->call('toggleBuildServerSentinel');
            },
            fn (): bool => (bool) $world['server']->settings()->value('is_build_server_sentinel_enabled'),
        ],
        'database.stop' => [
            fn () => Livewire::test(DatabaseHeading::class, ['database' => $world['database']])->call('stop'),
            fn (): bool => Bus::dispatched(JobDecorator::class, fn (JobDecorator $job): bool => $job->getAction() instanceof StopDatabase)->isNotEmpty(),
        ],
    };

    test()->actingAs($actor['user']);
    session(['currentTeam' => $actor['team']]);

    try {
        $run();
    } catch (AuthorizationException) {
        return '403';
    } catch (ModelNotFoundException) {
        return '404';
    } catch (HttpException $exception) {
        return (string) $exception->getStatusCode();
    }

    return $effectHappened() ? 'allow' : '403';
}
