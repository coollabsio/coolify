<?php

namespace Tests\Support;

use App\Queue\GoHandoff;
use BackedEnum;
use Illuminate\Contracts\Database\ModelIdentifier;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Queue\Jobs\RedisJob;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Redis;
use Lorisleiva\Actions\Decorators\JobDecorator;

/**
 * Reads the Laravel Redis queues in one form for both runtimes. Use it only with a disposable Redis.
 */
final class LaravelGoQueue
{
    /**
     * Turn each GoHandoff on the queues into the job that it dispatches. The dispatched jobs do not run.
     */
    public static function settle(): void
    {
        foreach (self::payloads() as [$queue, $payload]) {
            if (json_decode($payload, true)['job'] !== GoHandoff::class.'@handle') {
                continue;
            }
            Redis::connection()->lrem("queues:$queue", 1, $payload);
            Redis::connection()->lpop("queues:$queue:notify");
            (new RedisJob(app(), Queue::connection('redis'), $payload, $payload, 'redis', $queue))->fire();
        }
    }

    /**
     * The queued jobs, sorted. A model argument reads "Server:0".
     *
     * @return list<array{class: string, args: array<array-key, mixed>, queue: string, delay: int|null}>
     */
    public static function jobs(): array
    {
        $jobs = array_map(function (array $entry): array {
            [$queue, $payload] = $entry;
            $payload = json_decode($payload, true);
            $command = $payload['data']['command'] ?? null;
            if ($command === null) {
                return ['class' => $payload['job'], 'args' => $payload['data'], 'queue' => $queue, 'delay' => $payload['delay']];
            }
            $job = unserialize(str_starts_with($command, 'O:') ? $command : Crypt::decrypt($command));
            $class = $job instanceof JobDecorator ? $job->getAction()::class : $job::class;

            return ['class' => $class, 'args' => self::arguments($job), 'queue' => $queue, 'delay' => $payload['delay']];
        }, self::payloads());
        usort($jobs, fn (array $a, array $b): int => json_encode($a) <=> json_encode($b));

        return $jobs;
    }

    public static function clear(): void
    {
        foreach (self::queueNames() as $queue) {
            Redis::connection()->del("queues:$queue", "queues:$queue:delayed", "queues:$queue:reserved", "queues:$queue:notify");
        }
    }

    /**
     * @return list<array{string, string}>
     */
    private static function payloads(): array
    {
        $payloads = [];
        foreach (self::queueNames() as $queue) {
            foreach ([...Redis::connection()->lrange("queues:$queue", 0, -1), ...Redis::connection()->zrange("queues:$queue:delayed", 0, -1)] as $payload) {
                $payloads[] = [$queue, $payload];
            }
        }

        return $payloads;
    }

    /**
     * @return list<string>
     */
    public static function queueNames(): array
    {
        $prefix = config('database.redis.options.prefix').'queues:';

        // Go worker queues have the form queues:{name} and hold no Laravel payloads.
        return collect(Redis::connection()->keys('queues:*'))
            ->map(fn (string $key): string => preg_replace('/:(notify|delayed|reserved)$/', '', substr($key, strlen($prefix))))
            ->reject(fn (string $queue): bool => str_starts_with($queue, '{'))
            ->unique()->sort()->values()->all();
    }

    /**
     * @return array<array-key, mixed>
     */
    private static function arguments(object $job): array
    {
        if ($job instanceof JobDecorator) {
            return array_map(self::plain(...), $job->getParameters());
        }
        $arguments = [];
        foreach ((new \ReflectionClass($job))->getConstructor()?->getParameters() ?? [] as $parameter) {
            $name = $parameter->getName();
            $arguments[$name] = property_exists($job, $name)
                ? self::plain((new \ReflectionProperty($job, $name))->getValue($job))
                : 'not stored';
        }

        return $arguments;
    }

    private static function plain(mixed $value): mixed
    {
        return match (true) {
            $value instanceof Model => class_basename($value).':'.$value->getKey(),
            $value instanceof ModelIdentifier => class_basename($value->class).':'.json_encode($value->id),
            $value instanceof BackedEnum => $value->value,
            $value instanceof \DateTimeInterface => $value->format(DATE_ATOM),
            is_iterable($value) => array_map(self::plain(...), [...$value]),
            is_object($value) => [$value::class => array_map(self::plain(...), get_object_vars($value))],
            default => $value,
        };
    }
}
