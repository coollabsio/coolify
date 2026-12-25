<?php

namespace Tests\Support;

use App\Queue\GoHandoff;
use BackedEnum;
use Illuminate\Contracts\Database\ModelIdentifier;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Notifications\Notification;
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
        self::takeGoJobs();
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
     * Without PHP, Go gives its jobs only to its own worker. Queue them as GoHandoff, so that they compare with those of PHP.
     */
    private static function takeGoJobs(): void
    {
        $redis = fn (string ...$command): mixed => Redis::connection()->command('rawCommand', $command);
        $inbox = 'queues:{go-queues:'.config('database.redis.options.prefix').'inbox}';
        if (getenv('COOLIFY_GO_ONLY') !== 'true') {
            return;
        }
        foreach ($redis('LRANGE', $inbox, '0', '-1') ?: [] as $id) {
            $job = json_decode((string) $redis('HGET', "$inbox:payloads", $id), true);
            if ($job === null) {
                continue; // LaravelGoWorkers::fill() writes jobs without a payload.
            }
            Redis::connection()->rpush('queues:high', json_encode(['uuid' => $job['id'], 'job' => GoHandoff::class.'@handle', 'data' => $job, 'attempts' => 0]));
        }
        $redis('DEL', $inbox, "$inbox:payloads", "$inbox:notify");
    }

    /**
     * Make the delayed jobs of both runtimes ready now. Returns the time that they would wait, in seconds.
     *
     * @return list<int>
     */
    public static function skipDelays(): array
    {
        $due = Redis::connection()->eval(<<<'LUA'
            local due = {}
            for _, key in ipairs(redis.call('keys', '*:delayed')) do
                for _, member in ipairs(redis.call('zrange', key, 0, -1)) do
                    table.insert(due, redis.call('zscore', key, member))
                    redis.call('zadd', key, 0, member)
                end
            end
            return due
            LUA, 0);

        // PHP counts in seconds from the fixed time, and Go in milliseconds from the real time.
        return array_map(fn (string $at): int => (int) ($at > 1e11 ? round($at / 1000 - microtime(true)) : $at - now()->getTimestamp()), $due);
    }

    /**
     * The queued jobs, sorted. A model argument reads "Server:0". $except is the uuid of a job to leave out.
     *
     * @return list<array{class: string, args: array<array-key, mixed>, queue: string, delay: int|null}>
     */
    public static function jobs(?string $except = null): array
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

            // The next jobs of a chain wait inside the first one.
            $chained = array_map(function (string $next): array {
                $next = unserialize($next);

                return ['class' => $next::class, 'args' => self::arguments($next)];
            }, $job->chained ?? []);

            return ['class' => $class, 'args' => self::arguments($job), 'queue' => $queue, 'delay' => $payload['delay']] + ($chained === [] ? [] : ['chained' => $chained]);
        }, array_values(array_filter(self::payloads(), fn (array $entry): bool => $except === null || json_decode($entry[1], true)['uuid'] !== $except)));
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
     * The queue and the raw payload of each waiting job.
     *
     * @return list<array{string, string}>
     */
    public static function payloads(): array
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
        // The cast gives the state that the queue stores. A name that is not public has a "\0scope\0" prefix.
        $stored = [];
        foreach ((array) $job as $key => $value) {
            $stored[substr($key, (int) strrpos("\0$key", "\0"))] = $value;
        }
        $arguments = [];
        foreach ((new \ReflectionClass($job))->getConstructor()?->getParameters() ?? [] as $parameter) {
            $name = $parameter->getName();
            $arguments[$name] = array_key_exists($name, $stored) ? self::plain($stored[$name]) : 'not stored';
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
            $value instanceof Notification => [$value::class => array_map(self::plain(...), array_diff_key(get_object_vars($value), ['id' => true]))],
            is_object($value) => [$value::class => array_map(self::plain(...), get_object_vars($value))],
            default => $value,
        };
    }
}
