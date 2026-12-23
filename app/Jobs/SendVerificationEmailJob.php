<?php

namespace App\Jobs;

use App\Models\User;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;

class SendVerificationEmailJob implements ShouldQueue
{
    use Queueable;

    public $tries = 3;

    public $backoff = 10;

    public function __construct(public User $user)
    {
        $this->onQueue('high');
    }

    /**
     * On Cloud, only the emailed link proves the email address of a new account, whatever the
     * sign-up path. The root user (id 0) is the first account of the instance and needs no link.
     */
    public static function dispatchForNewAccount(User $user): void
    {
        if (isCloud() && $user->id !== 0) {
            static::dispatch($user)->afterCommit();
        }
    }

    /**
     * Execute the job.
     */
    public function handle(): void
    {
        $this->user->sendVerificationEmail();
    }
}
