<?php

namespace App\Policies;

use App\Models\GithubApp;
use App\Models\User;

class GithubAppPolicy
{
    /**
     * Determine whether the user can view any models.
     */
    public function viewAny(User $user): bool
    {
        return true;
    }

    /**
     * Determine whether the user can view the model.
     * A public source (the seeded Public GitHub) holds no credentials, so every user can use it.
     */
    public function view(User $user, GithubApp $githubApp): bool
    {
        if ($githubApp->is_system_wide || $githubApp->is_public) {
            return true;
        }

        return $user->teams->contains('id', $githubApp->team_id);
    }

    /**
     * Determine whether the user can create models.
     */
    public function create(User $user): bool
    {
        return $user->isAdmin();
    }

    /**
     * Determine whether the user can make a Github App available to every team on the instance.
     */
    public function makeSystemWide(User $user): bool
    {
        return $user->canAccessSystemResources();
    }

    /**
     * Determine whether the user can update the model.
     */
    public function update(User $user, GithubApp $githubApp): bool
    {
        if ($githubApp->is_system_wide) {
            return $user->canAccessSystemResources();
        }

        // Guard null team_id (e.g. post-delete Livewire re-render of @can checks).
        if ($githubApp->team_id === null) {
            return false;
        }

        return $user->isAdminOfTeam($githubApp->team_id);
    }

    /**
     * Determine whether the user can delete the model.
     */
    public function delete(User $user, GithubApp $githubApp): bool
    {
        if ($githubApp->is_system_wide) {
            return $user->canAccessSystemResources();
        }

        // Guard null team_id (e.g. post-delete Livewire re-render of @can checks).
        if ($githubApp->team_id === null) {
            return false;
        }

        return $user->isAdminOfTeam($githubApp->team_id);
    }

    /**
     * Determine whether the user can restore the model.
     */
    public function restore(User $user, GithubApp $githubApp): bool
    {
        return false;
    }

    /**
     * Determine whether the user can permanently delete the model.
     */
    public function forceDelete(User $user, GithubApp $githubApp): bool
    {
        return false;
    }
}
