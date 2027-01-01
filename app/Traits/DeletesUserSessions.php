<?php

namespace App\Traits;

use App\Actions\User\EndUserSessions;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\Session;

trait DeletesUserSessions
{
    /**
     * Delete all sessions for this user.
     * This will force the user to log in again on all devices.
     * API tokens stay valid: they are separate credentials, which the user reviews and revokes on the API tokens page.
     */
    public function deleteAllSessions(): void
    {
        // Invalidate the current session only when it belongs to this user, not to an admin who changes it
        if (Auth::id() === $this->id) {
            Session::invalidate();
            Session::regenerateToken();
        }
        EndUserSessions::run($this->id);
    }

    /**
     * Boot the trait.
     */
    protected static function bootDeletesUserSessions()
    {
        static::updated(function ($user) {
            // Check if password was changed
            if ($user->wasChanged('password')) {
                $user->deleteAllSessions();
            }
        });
    }
}
