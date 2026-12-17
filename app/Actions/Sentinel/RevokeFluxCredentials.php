<?php

namespace App\Actions\Sentinel;

use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Log;
use Lorisleiva\Actions\Concerns\AsAction;
use Throwable;

/**
 * Tells Flux to refuse the credentials that Coolify issued to a Node until now and to close its connection,
 * after a Sentinel token rotation or a Node delete. A Sentinel with the current token gets a new credential
 * from its next assignment. Best effort: without it, the earlier credentials expire after 15 minutes.
 */
class RevokeFluxCredentials
{
    use AsAction;

    public function handle(string $nodeUuid): bool
    {
        $url = config('constants.flux.internal_url');
        $token = config('constants.flux.internal_token');
        if (! is_string($url) || $url === '' || ! is_string($token) || $token === '') {
            return false;
        }

        try {
            $response = Http::withToken($token)->acceptJson()->connectTimeout(5)->timeout(10)
                ->post(rtrim($url, '/').'/v1/servers/revoke', ['server_id' => $nodeUuid]);
        } catch (Throwable $exception) {
            Log::warning('Flux could not revoke the credentials of a Node.', ['node_uuid' => $nodeUuid, 'error' => $exception->getMessage()]);

            return false;
        }
        if ($response->failed()) {
            Log::warning('Flux could not revoke the credentials of a Node.', ['node_uuid' => $nodeUuid, 'status' => $response->status()]);
        }

        return $response->successful();
    }
}
