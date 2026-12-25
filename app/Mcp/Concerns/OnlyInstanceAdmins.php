<?php

namespace App\Mcp\Concerns;

/**
 * A tool that only an instance admin with a token of the root team can use. The REST routes check the same.
 */
trait OnlyInstanceAdmins
{
    public function shouldRegister(): bool
    {
        $user = request()->user();
        $teamId = $user?->currentAccessToken()?->team_id;

        return parent::shouldRegister() && $teamId !== null && (int) $teamId === 0 && $user->isInstanceAdmin();
    }
}
