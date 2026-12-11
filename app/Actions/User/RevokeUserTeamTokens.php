<?php

namespace App\Actions\User;

use App\Models\PersonalAccessToken;
use App\Models\User;
use Illuminate\Database\Eloquent\Builder;

/**
 * Deletes the API tokens of users when their access changes. Each deleted token gets an audit
 * event in its team, so the owner can see why a token stopped working.
 */
class RevokeUserTeamTokens
{
    public static function forUserTeam(User|int $user, int|string $teamId, string $reason): int
    {
        return self::revoke(self::baseQuery()
            ->where('tokenable_id', self::userId($user))
            ->where('team_id', $teamId), $reason);
    }

    public static function forUser(User|int $user, string $reason): int
    {
        return self::revoke(self::baseQuery()
            ->where('tokenable_id', self::userId($user)), $reason);
    }

    public static function forTeam(int|string $teamId, string $reason): int
    {
        return self::revoke(self::baseQuery()
            ->where('team_id', $teamId), $reason);
    }

    private static function revoke(Builder $query, string $reason): int
    {
        $tokens = $query->get(['id', 'name', 'team_id', 'tokenable_id']);
        if ($tokens->isEmpty()) {
            return 0;
        }

        $deleted = PersonalAccessToken::query()->whereKey($tokens->modelKeys())->delete();

        foreach ($tokens as $token) {
            auditLog('system.api_token.revoked', [
                'team_id' => $token->team_id === null ? null : (int) $token->team_id,
                'api_token_name' => $token->name,
                'token_owner_id' => $token->tokenable_id,
                'reason' => $reason,
            ]);
        }

        return $deleted;
    }

    private static function baseQuery(): Builder
    {
        return PersonalAccessToken::query()
            ->where('tokenable_type', User::class);
    }

    private static function userId(User|int $user): int
    {
        return $user instanceof User ? $user->id : $user;
    }
}
