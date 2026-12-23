<?php

namespace App\Console\Commands;

use App\Actions\ApiToken\NotifyFailingApiToken;
use App\Console\ApiPilotCommand;
use App\Models\PersonalAccessToken;

class NotifyTokenFailure extends ApiPilotCommand
{
    protected $signature = 'api:notify-token-failure';

    protected function processReport(array $report): int
    {
        $id = $report['token_id'] ?? null;
        if (! is_string($report['digest'] ?? null) || ! preg_match('/\A[a-f0-9]{64}\z/', $report['digest'])
            || ($id !== null && (! is_int($id) || $id < 1))
            || ! in_array($report['status'] ?? null, [401, 403], true)) {
            return self::INVALID;
        }

        $token = PersonalAccessToken::query()->where('token', $report['digest'])
            ->when($id, fn ($query) => $query->whereKey($id))->first();

        NotifyFailingApiToken::run($token, ($report['method'] ?? 'GET').' '.$report['path'].' → '.$report['status']);

        return self::SUCCESS;
    }
}
