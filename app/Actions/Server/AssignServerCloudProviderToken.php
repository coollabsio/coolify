<?php

namespace App\Actions\Server;

use App\Models\CloudProviderToken;
use App\Models\Server;
use Illuminate\Support\Facades\Http;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The cloud provider token of a server (Cloud token page). Livewire\Server\CloudProviderToken\Show and its Svelte
 * version (Web\Server\ServerCloudProviderTokenController) use this action. The caller authorizes the user
 * (`update` on the server) and loads the token from the team of the server.
 */
class AssignServerCloudProviderToken
{
    use AsAction;

    /**
     * Checks that the token works and can access this server, then makes it the token of the server.
     *
     * @return string|null the error message, or null when the token was assigned
     */
    public function handle(Server $server, CloudProviderToken $token): ?string
    {
        $validationResult = $this->validateTokenForServer($server, $token);
        if (! $validationResult['valid']) {
            return $validationResult['error'];
        }

        $server->cloudProviderToken()->associate($token);
        $server->save();

        auditLog('ui.server.cloud_token_assigned', [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
            'cloud_token_uuid' => $token->uuid,
            'cloud_token_name' => $token->name,
            'provider' => $token->provider,
        ]);

        return null;
    }

    /**
     * The provider of the server and its display name.
     *
     * @return array{provider: string, providerName: string}
     */
    public static function providerOf(Server $server): array
    {
        $provider = match (true) {
            filled($server->vultr_instance_id) => 'vultr',
            filled($server->digitalocean_droplet_id) => 'digitalocean',
            filled($server->hostinger_virtual_machine_id) => 'hostinger',
            default => 'hetzner',
        };

        return [
            'provider' => $provider,
            'providerName' => match ($provider) {
                'vultr' => 'Vultr',
                'digitalocean' => 'DigitalOcean',
                'hostinger' => 'Hostinger',
                default => 'Hetzner',
            },
        ];
    }

    /**
     * "Validate token": checks the token of the server with its provider.
     *
     * @return array{type: 'success'|'error', message: string}
     */
    public static function validateCurrent(Server $server, string $providerName): array
    {
        $token = $server->cloudProviderToken;
        if (! $token) {
            return ['type' => 'error', 'message' => "No {$providerName} token is associated with this server."];
        }

        $response = Http::withHeaders([
            'Authorization' => 'Bearer '.$token->token,
        ])->timeout(10)->get(self::validationEndpoint($token->provider));

        auditLog('ui.server.cloud_token_validated', [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
            'cloud_token_uuid' => $token->uuid,
            'cloud_token_name' => $token->name,
            'provider' => $token->provider,
            'valid' => $response->successful(),
        ]);

        return $response->successful()
            ? ['type' => 'success', 'message' => "{$providerName} token is valid and working."]
            : ['type' => 'error', 'message' => "{$providerName} token is invalid or has insufficient permissions."];
    }

    /**
     * @return array{valid: bool, error?: string}
     */
    private function validateTokenForServer(Server $server, CloudProviderToken $token): array
    {
        try {
            $response = Http::withHeaders([
                'Authorization' => 'Bearer '.$token->token,
            ])->timeout(10)->get(self::validationEndpoint($token->provider));

            if (! $response->successful()) {
                return [
                    'valid' => false,
                    'error' => 'This token is invalid or has insufficient permissions.',
                ];
            }

            if ($server->hetzner_server_id) {
                $serverResponse = Http::withHeaders([
                    'Authorization' => 'Bearer '.$token->token,
                ])->timeout(10)->get("https://api.hetzner.cloud/v1/servers/{$server->hetzner_server_id}");

                if (! $serverResponse->successful()) {
                    return [
                        'valid' => false,
                        'error' => 'This token cannot access this server. It may belong to a different Hetzner project.',
                    ];
                }
            }

            if ($server->vultr_instance_id) {
                $serverResponse = Http::withHeaders([
                    'Authorization' => 'Bearer '.$token->token,
                ])->timeout(10)->get("https://api.vultr.com/v2/instances/{$server->vultr_instance_id}");

                if (! $serverResponse->successful()) {
                    return [
                        'valid' => false,
                        'error' => 'This token cannot access this instance. It may belong to a different Vultr account.',
                    ];
                }
            }

            if ($server->digitalocean_droplet_id) {
                $serverResponse = Http::withToken($token->token)
                    ->timeout(10)
                    ->get("https://api.digitalocean.com/v2/droplets/{$server->digitalocean_droplet_id}");

                if (! $serverResponse->successful()) {
                    return [
                        'valid' => false,
                        'error' => 'This token cannot access this droplet. It may belong to a different DigitalOcean account.',
                    ];
                }
            }

            if ($server->hostinger_virtual_machine_id) {
                $serverResponse = Http::withToken($token->token)
                    ->acceptJson()
                    ->timeout(10)
                    ->get("https://developers.hostinger.com/api/vps/v1/virtual-machines/{$server->hostinger_virtual_machine_id}");

                if (! $serverResponse->successful()) {
                    return [
                        'valid' => false,
                        'error' => 'This token cannot access this VPS. It may belong to a different Hostinger account.',
                    ];
                }
            }

            return ['valid' => true];
        } catch (\Throwable $e) {
            return [
                'valid' => false,
                'error' => 'Failed to validate token: '.$e->getMessage(),
            ];
        }
    }

    private static function validationEndpoint(string $provider): string
    {
        return match ($provider) {
            'vultr' => 'https://api.vultr.com/v2/account',
            'digitalocean' => 'https://api.digitalocean.com/v2/account',
            'hostinger' => 'https://developers.hostinger.com/api/vps/v1/virtual-machines',
            default => 'https://api.hetzner.cloud/v1/servers',
        };
    }
}
