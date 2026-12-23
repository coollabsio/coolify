<?php

namespace App\Jobs;

use App\Models\User;
use Illuminate\Contracts\Bus\Dispatcher;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Support\Facades\DB;
use Throwable;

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
     * The job is queued after the transaction commits. A queue error is only reported, because
     * the account exists then and the user can resend the email from the verify page.
     */
    public static function dispatchForNewAccount(User $user): void
    {
        if (isCloud() && $user->id !== 0) {
            DB::afterCommit(function () use ($user): void {
                try {
                    app(Dispatcher::class)->dispatch(new static($user));
                } catch (Throwable $exception) {
                    report($exception);
                }
            });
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
