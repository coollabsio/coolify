<?php

use App\Models\Application;
use App\Models\InstanceSettings;
use App\Queue\GoHandoff;
use App\Services\GoWorkers;
use Illuminate\Contracts\Broadcasting\ShouldBroadcast;
use Illuminate\Contracts\Broadcasting\ShouldBroadcastNow;
use Illuminate\Contracts\Bus\Dispatcher;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Notifications\Notification;
use Illuminate\Support\Facades\Broadcast;
use Illuminate\Support\Facades\Queue;
use Lorisleiva\Actions\Decorators\JobDecorator;

uses(RefreshDatabase::class);

/*
 * The Go worker embeds the queue of each class that it can run. A Go handler always has its class in GoHandoff::ALLOWED:
 * TestLiveJobCoverage in backend/cmd/worker and LaravelGoLiveNotificationsTest check that.
 */

/** An argument that a constructor accepts. The queue of no class depends on it. */
function goQueueArgument(ReflectionParameter $parameter): mixed
{
    if ($parameter->isDefaultValueAvailable()) {
        return $parameter->getDefaultValue();
    }
    $type = $parameter->getType();
    if ($type === null || $type->allowsNull()) {
        return null;
    }
    $name = ($type instanceof ReflectionUnionType ? $type->getTypes()[0] : $type)->getName();

    return match ($name) {
        'int', 'float' => 1,
        'string' => 'text',
        'bool' => false,
        'array' => [],
        default => match (true) {
            enum_exists($name) => $name::cases()[0],
            is_a($name, Model::class, true) => (new ((new ReflectionClass($name))->isAbstract() ? Application::class : $name))->setRawAttributes(['id' => 1, 'uuid' => 'uuid']),
            default => (new ReflectionClass($name))->newInstanceWithoutConstructor(),
        },
    };
}

/** The class as PHP dispatches it, after its own code chose the queue. */
function goQueueJob(string $class): object
{
    if (method_exists($class, 'makeJob')) {
        $action = app($class);
        $run = method_exists($class, 'asJob') ? $action->asJob(...) : $action->handle(...);
        $parameters = (new ReflectionFunction($run))->getParameters();

        return $class::makeJob(...array_map(goQueueArgument(...), $parameters));
    }
    $reflection = new ReflectionClass($class);
    $job = $reflection->newInstanceWithoutConstructor();
    try {
        $reflection->getConstructor()?->invokeArgs($job, array_map(goQueueArgument(...), $reflection->getConstructor()->getParameters()));
    } catch (Throwable $e) {
        // Some constructors read the record after they set the queue. Without a queue, the result would be a guess.
        if (($job->queue ?? null) === null) {
            throw $e;
        }
    }

    return $job;
}

/** The queue that Laravel puts the class on. */
function goQueueOf(string $class): string
{
    $job = goQueueJob($class);
    if ($job instanceof Notification ? ! $job instanceof ShouldQueue : $job instanceof ShouldBroadcastNow) {
        // PHP does not queue it. It runs inside of GoHandoff, which is on this queue.
        return 'high';
    }
    if ($job instanceof Notification) {
        expect(method_exists($job, 'viaQueues'))->toBeFalse("$class chooses a queue for each channel, which queues.json cannot show.");

        return $job->queue ?? 'default';
    }

    Queue::fake();
    $job instanceof ShouldBroadcast ? Broadcast::queue($job) : app(Dispatcher::class)->dispatchToQueue($job);
    $pushed = collect(Queue::pushedJobs())->flatten(1)->sole();

    return $pushed['queue'] ?? 'default';
}

/** @return list<string> The parameters of the constructor, or of the action, by which the Go worker reads a payload of Horizon. */
function goQueueParameters(string $class): array
{
    $action = method_exists($class, 'makeJob');
    if ($action) {
        $method = new ReflectionFunction(method_exists($class, 'asJob') ? app($class)->asJob(...) : app($class)->handle(...));
    } else {
        $method = (new ReflectionClass($class))->getConstructor();
    }
    $parameters = $method?->getParameters() ?? [];
    $type = ($parameters[0] ?? null)?->getType();
    if ($action && $type instanceof ReflectionNamedType && is_a($type->getName(), JobDecorator::class, true)) {
        array_shift($parameters);
    }

    return array_map(fn (ReflectionParameter $parameter): string => $parameter->getName(), $parameters);
}

/** @return array<string, int> The pools of Horizon on Cloud and their default number of processes for each node. */
function goQueueCloudPools(): array
{
    $before = $_SERVER['SELF_HOSTED'] ?? null;
    $_SERVER['SELF_HOSTED'] = 'false';
    try {
        $supervisors = (require config_path('horizon.php'))['environments']['production'];
    } finally {
        if ($before === null) {
            unset($_SERVER['SELF_HOSTED']);
        } else {
            $_SERVER['SELF_HOSTED'] = $before;
        }
    }
    foreach ($supervisors as $supervisor) {
        expect($supervisor['minProcesses'])->toBe($supervisor['maxProcesses']);
    }

    return array_column($supervisors, 'maxProcesses', 'queue');
}

it('gives the Go worker the queue of each class and the pools of Horizon', function () {
    InstanceSettings::forceCreate(['id' => 0]);
    $classes = [];
    foreach (['self_hosted' => true, 'cloud' => false] as $installation => $selfHosted) {
        config(['constants.coolify.self_hosted' => $selfHosted]);
        foreach (GoHandoff::ALLOWED as $class) {
            $classes[$class][$installation] = goQueueOf($class);
        }
    }
    foreach (array_keys($classes) as $class) {
        $classes[$class]['arguments'] = goQueueParameters($class);
    }
    ksort($classes);
    $pools = goQueueCloudPools();
    expect(GoWorkers::QUEUES)->toEqualCanonicalizing(array_keys($pools));
    $file = base_path('backend/internal/live/queues.json');
    if (getenv('LARAVEL_GO_UPDATE_METADATA')) {
        $lines = array_map(fn (string $class): string => '        '.json_encode($class).': '.json_encode($classes[$class]), array_keys($classes));
        file_put_contents($file, "{\n    \"cloud_pools\": ".json_encode($pools).",\n    \"classes\": {\n".implode(",\n", $lines)."\n    }\n}\n");
    }

    expect(json_decode(file_get_contents($file), true))
        ->toBe(['cloud_pools' => $pools, 'classes' => $classes], 'queues.json is old. Run LARAVEL_GO_UPDATE_METADATA=1 php artisan test --compact tests/Feature/LaravelGoQueuesTest.php.');
});
