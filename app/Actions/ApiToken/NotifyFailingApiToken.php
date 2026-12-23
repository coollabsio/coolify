<?php

namespace App\Actions\ApiToken;

use App\Models\PersonalAccessToken;
use App\Models\Team;
use App\Notifications\ApiTokenFailingNotification;
use Illuminate\Support\Facades\Cache;
use Lorisleiva\Actions\Concerns\AsAction;

class NotifyFailingApiToken
{
    use AsAction;

    private const NOTIFICATION_INTERVAL_SECONDS = 86400;

    public function handle(?PersonalAccessToken $token, string $lastRequest): void
    {
        if (! $token || ! $token->team_id) {
            return;
        }

        if (! Cache::add("api-token-failing-notified:{$token->id}", true, self::NOTIFICATION_INTERVAL_SECONDS)) {
            return;
        }

        Team::find($token->team_id)?->notify(new ApiTokenFailingNotification(
            token: $token,
            failedRequests: (int) config('api.failed_request_rate_limit'),
            lastRequest: $lastRequest,
        ));
    }
}
