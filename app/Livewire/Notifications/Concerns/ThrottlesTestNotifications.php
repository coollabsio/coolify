<?php

namespace App\Livewire\Notifications\Concerns;

use Closure;
use Illuminate\Support\Facades\RateLimiter;

trait ThrottlesTestNotifications
{
    /**
     * Runs the send of a test notification at most once in 10 seconds for each team and channel. Each send can hold
     * a queue worker or this web worker until the receiving endpoint answers, and one Livewire request can carry many
     * calls of the test action.
     */
    private function throttleTestNotification(string $channel, Closure $send): void
    {
        $executed = RateLimiter::attempt("test-notification:{$channel}:{$this->team->id}", 1, $send, 10);

        if (! $executed) {
            throw new \Exception('Too many test notifications. Wait a few seconds and try again.');
        }
    }
}
