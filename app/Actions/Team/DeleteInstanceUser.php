<?php

namespace App\Actions\Team;

use App\Enums\Role;
use App\Models\User;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Delete user on Team > Admin View (Livewire\Team\AdminView and Web\Team\TeamAdminViewController). The callers check
 * isInstanceAdmin() and the password first.
 */
class DeleteInstanceUser
{
    use AsAction;

    /**
     * @return string|null the error for the toast, or null after the delete
     */
    public function handle(User $actor, int $userId): ?string
    {
        if (! $actor->isInstanceAdmin()) {
            return 'You are not authorized to delete users';
        }

        $user = User::find($userId);
        if (! $user) {
            return 'User not found';
        }

        if ($error = self::deletionError($actor, $user)) {
            return $error;
        }

        try {
            $user->delete();
            auditLog('ui.user.deleted', [
                'team_id' => currentTeam()?->id,
                'resource' => 'user',
                'deleted_user_id' => $user->id,
            ]);
        } catch (\Exception $e) {
            return $e->getMessage();
        }

        return null;
    }

    /**
     * Instance admins may delete other users, but never the root user, their
     * own account (use the profile instead), or a user whose role in the root
     * team is higher than their own.
     */
    public static function deletionError(User $actor, User $target): ?string
    {
        if ($target->id === 0) {
            return 'The root user cannot be deleted.';
        }

        if ($target->id === $actor->id) {
            return 'Delete your own account from your profile.';
        }

        $actorRole = self::rootTeamRole($actor);
        $targetRole = self::rootTeamRole($target);

        if (! $actorRole || ($targetRole && $targetRole->gt($actorRole))) {
            return 'You cannot delete a user with a higher role in the root team.';
        }

        return null;
    }

    private static function rootTeamRole(User $user): ?Role
    {
        $role = $user->teams()->where('teams.id', 0)->first()?->pivot?->role;

        return $role ? Role::tryFrom($role) : null;
    }
}
