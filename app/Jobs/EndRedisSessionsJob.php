<?php

namespace App\Jobs;

use App\Actions\User\EndUserSessions;
use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Bus\Dispatchable;
use Illuminate\Queue\InteractsWithQueue;
use Illuminate\Queue\SerializesModels;

/**
 * Tries again to end the Redis sessions of a user after Redis failed.
 */
class EndRedisSessionsJob implements ShouldQueue
{
    use Dispatchable, InteractsWithQueue, Queueable, SerializesModels;

    public int $tries = 5;

    /** @var array<int, int> */
    public array $backoff = [10, 30, 60, 300];

    public function __construct(public int $userId) {}

    public function handle(): void
    {
        EndUserSessions::endRedisSessions($this->userId);
    }
}
