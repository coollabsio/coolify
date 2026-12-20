<?php

namespace App\Actions\ApiToken;

use App\Models\User;
use Carbon\CarbonInterface;
use Illuminate\Support\Facades\DB;
use Laravel\Sanctum\NewAccessToken;
use Laravel\Sanctum\PersonalAccessToken;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Creates an API token, or saves the access of an existing one, with the audit log entry. The token value of an
 * existing token does not change. Livewire\Security\ApiTokens and Web\Security\ApiTokenController authorize and run
 * ResolveApiTokenAccess first.
 */
class SaveApiToken
{
    use AsAction;

    /**
     * @param  list<string>  $permissions
     * @param  list<array{scope: string, uuid: string}>|null  $scopes
     * @param  int|string|null  $expiresInDays  days, null for never, or ResolveApiTokenAccess::KEEP_EXPIRY for an existing token
     * @return NewAccessToken|null the new token with its plain text value, or null after an update
     */
    public function handle(User $user, int $teamId, ?PersonalAccessToken $token, string $description, array $permissions, ?array $scopes, int|string|null $expiresInDays): ?NewAccessToken
    {
        if ($token === null) {
            $expiresAt = self::limitTerminalTokenExpiry($permissions, filled($expiresInDays) ? now()->addDays((int) $expiresInDays) : null);
            // One transaction, so a token never exists team-wide when saving its scopes fails.
            $newToken = DB::transaction(function () use ($user, $description, $permissions, $expiresAt, $teamId, $scopes) {
                $newToken = $user->createToken($description, $permissions, $expiresAt, $teamId);
                $newToken->accessToken->forceFill(['scopes' => $scopes])->save();

                return $newToken;
            });
            auditLog('ui.api_token.created', [
                'team_id' => $teamId,
                'api_token_name' => $description,
                'abilities' => $permissions,
                'scopes' => $scopes,
                'expires_at' => $expiresAt?->toIso8601String(),
            ]);

            return $newToken;
        }

        $before = ['abilities' => $token->abilities, 'scopes' => $token->scopes, 'expires_at' => $token->expires_at?->toIso8601String()];
        $token->forceFill([
            'name' => $description,
            'abilities' => $permissions,
            'scopes' => $scopes,
        ]);
        if ($expiresInDays !== ResolveApiTokenAccess::KEEP_EXPIRY) {
            $token->forceFill([
                'expires_at' => filled($expiresInDays) ? now()->addDays((int) $expiresInDays) : null,
                // A new expiry date needs a new expiration warning.
                'api_token_expiration_warning_sent_at' => null,
            ]);
        }
        $limitedExpiry = self::limitTerminalTokenExpiry($permissions, $token->expires_at);
        if ($limitedExpiry != $token->expires_at) {
            $token->forceFill(['expires_at' => $limitedExpiry, 'api_token_expiration_warning_sent_at' => null]);
        }
        $token->save();

        auditLog('ui.api_token.updated', [
            'team_id' => $teamId,
            'api_token_name' => $token->name,
            'before' => $before,
            'after' => ['abilities' => $permissions, 'scopes' => $scopes, 'expires_at' => $token->expires_at?->toIso8601String()],
        ]);

        return null;
    }

    /**
     * Terminal tokens can run commands on servers, so they always expire after at most 90 days.
     *
     * @param  list<string>  $permissions
     */
    public static function limitTerminalTokenExpiry(array $permissions, ?CarbonInterface $expiresAt): ?CarbonInterface
    {
        if (! in_array('terminal', $permissions, true)) {
            return $expiresAt;
        }

        $maxExpiry = now()->addDays(90);

        return $expiresAt === null || $expiresAt->greaterThan($maxExpiry) ? $maxExpiry : $expiresAt;
    }
}
