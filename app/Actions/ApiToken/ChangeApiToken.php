<?php

namespace App\Actions\ApiToken;

use Laravel\Sanctum\PersonalAccessToken;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The row actions of an API token: pause or resume, roll, and revoke, each with its audit log entry.
 * Livewire\Security\ApiTokens and Web\Security\ApiTokenController find the token of the user in the team and
 * authorize (`update`, or `delete` for revoke) first.
 */
class ChangeApiToken
{
    use AsAction;

    /**
     * @param  'pause'|'resume'|'roll'|'revoke'  $change
     * @return string|null the new plain text value after `roll`, else null
     */
    public function handle(PersonalAccessToken $token, string $change, int $teamId): ?string
    {
        return match ($change) {
            'pause', 'resume' => $this->setPaused($token, $change === 'pause', $teamId),
            'roll' => $this->roll($token),
            'revoke' => $this->revoke($token, $teamId),
        };
    }

    /**
     * The caller sends the wanted state, so a stale page cannot resume a token that another page paused.
     */
    private function setPaused(PersonalAccessToken $token, bool $paused, int $teamId): null
    {
        if ($token->isPaused() !== $paused) {
            $token->forceFill(['paused_at' => $paused ? now() : null])->save();
            auditLog($paused ? 'ui.api_token.paused' : 'ui.api_token.resumed', [
                'team_id' => $teamId,
                'api_token_name' => $token->name,
            ]);
        }

        return null;
    }

    private function roll(PersonalAccessToken $token): string
    {
        $plainTextToken = $token->roll();
        auditLog('ui.api_token.rolled', [
            'team_id' => $token->team_id,
            'api_token_name' => $token->name,
        ]);

        return $plainTextToken;
    }

    private function revoke(PersonalAccessToken $token, int $teamId): null
    {
        $tokenName = $token->name;
        $token->delete();
        auditLog('ui.api_token.revoked', [
            'team_id' => $teamId,
            'api_token_name' => $tokenName,
        ]);

        return null;
    }
}
