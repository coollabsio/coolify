<?php

namespace App\Policies;

use App\Models\PrivateKey;
use App\Models\User;
use Illuminate\Auth\Access\Response;

class PrivateKeyPolicy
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
     */
    public function view(User $user, PrivateKey $privateKey): bool
    {
        // Handle null team_id
        if ($privateKey->team_id === null) {
            return false;
        }

        // System resource (team_id=0): Only root team admins/owners can access
        if ($privateKey->team_id === 0) {
            return $user->canAccessSystemResources();
        }

        // Regular resource: Check team membership
        return $user->teams->contains('id', $privateKey->team_id);
    }

    /**
     * Determine whether the user can create models.
     */
    public function create(User $user): bool
    {
        // Only admins/owners can create private keys
        // Members should not be able to create SSH keys that could be used for deployments
        return $user->isAdmin();
    }

    /**
     * Determine whether the user can update the model.
     */
    public function update(User $user, PrivateKey $privateKey): bool
    {
        // Handle null team_id
        if ($privateKey->team_id === null) {
            return false;
        }

        // System resource (team_id=0): Only root team admins/owners can update
        if ($privateKey->team_id === 0) {
            return $user->canAccessSystemResources();
        }

        // Regular resource: Must be admin/owner of the team
        return $user->isAdminOfTeam($privateKey->team_id)
            && $user->teams->contains('id', $privateKey->team_id);
    }

    /**
     * Determine whether the user can make the key the deploy key of an application. A deployment copies the
     * deploy key to the server of the application, so the key that Coolify uses to log in to its own host
     * needs an admin of the key's team, like ServerPolicy::placeResource() for the localhost server.
     */
    public function useAsDeployKey(User $user, PrivateKey $privateKey): Response
    {
        if ($privateKey->team_id === null) {
            return Response::deny();
        }

        $isKeyOfCoolifyHost = $privateKey->id === 0 || $privateKey->servers()
            ->where(fn ($query) => $query->where('id', 0)->orWhere('ip', 'host.docker.internal'))
            ->exists();

        return ! $isKeyOfCoolifyHost || $user->isAdminOfTeam($privateKey->team_id)
            ? Response::allow()
            : Response::deny('Only an admin can use the private key of the server that runs Coolify as a deploy key.');
    }

    /**
     * Determine whether the user can delete the model.
     */
    public function delete(User $user, PrivateKey $privateKey): bool
    {
        // Handle null team_id
        if ($privateKey->team_id === null) {
            return false;
        }

        // System resource (team_id=0): Only root team admins/owners can delete
        if ($privateKey->team_id === 0) {
            return $user->canAccessSystemResources();
        }

        // Regular resource: Must be admin/owner of the team
        return $user->isAdminOfTeam($privateKey->team_id)
            && $user->teams->contains('id', $privateKey->team_id);
    }

    /**
     * Determine whether the user can restore the model.
     */
    public function restore(User $user, PrivateKey $privateKey): bool
    {
        return false;
    }

    /**
     * Determine whether the user can permanently delete the model.
     */
    public function forceDelete(User $user, PrivateKey $privateKey): bool
    {
        return false;
    }
}
