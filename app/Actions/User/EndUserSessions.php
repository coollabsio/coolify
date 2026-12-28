<?php

namespace App\Actions\User;

use App\Jobs\EndRedisSessionsJob;
use Illuminate\Cache\RedisStore;
use Illuminate\Contracts\Encryption\DecryptException;
use Illuminate\Redis\Connections\PhpRedisConnection;
use Illuminate\Session\CacheBasedSessionHandler;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Session;

/**
 * Signs a user out on all devices, with the `database` and the `redis` session driver.
 */
class EndUserSessions
{
    public static function run(int $userId): void
    {
        DB::table('sessions')->where('user_id', $userId)->delete();
        // Redis does not roll back with the database. The change is saved, so a Redis error must not reach the caller or stop the next callback.
        DB::afterCommit(fn () => rescue(
            fn () => self::endRedisSessions($userId),
            // The queue can use the same Redis. EndRedisSessionsJob::dispatch() would push the job after this rescue().
            fn () => rescue(fn () => Bus::dispatch(new EndRedisSessionsJob($userId))),
        ));
    }

    /**
     * Only the encrypted payload of a Redis session names its user, so this opens each session.
     */
    public static function endRedisSessions(int $userId): void
    {
        $handler = Session::getHandler();
        $store = $handler instanceof CacheBasedSessionHandler ? $handler->getCache()->getStore() : null;
        $connection = $store instanceof RedisStore ? $store->connection() : null;
        if (! $connection instanceof PhpRedisConnection) {
            return;
        }

        $loginKey = Auth::guard('web')->getName();
        $prefix = $connection->_prefix('').$store->getPrefix();
        $pattern = addcslashes($prefix, '\\*?[').str_repeat('?', 40);
        $cursor = version_compare((string) phpversion('redis'), '6.1.0', '>=') ? null : '0';
        do {
            $page = $connection->scan($cursor, ['match' => $pattern, 'count' => 1000]);
            if ($page === false) {
                return;
            }
            [$cursor, $keys] = $page;
            $keys = array_map(fn (string $key): string => substr($key, strlen($connection->_prefix(''))), $keys);
            foreach ($keys === [] ? [] : $connection->mget($keys) as $index => $value) {
                if (self::userOf($value, $loginKey) === $userId) {
                    $connection->del($keys[$index]);
                }
            }
        } while ((string) $cursor !== '0');
    }

    /**
     * Returns null for a guest and for a value that is not a session, because other cache values can have a key of the same length.
     */
    private static function userOf(?string $value, string $loginKey): ?int
    {
        $payload = @unserialize((string) $value, ['allowed_classes' => false]);
        if (! is_string($payload)) {
            return null;
        }

        try {
            $session = @unserialize(Crypt::decrypt($payload), ['allowed_classes' => false]);
        } catch (DecryptException) {
            return null;
        }

        return is_array($session) && isset($session[$loginKey]) ? (int) $session[$loginKey] : null;
    }
}
