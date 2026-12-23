<?php

namespace App\Actions\CloudProviderToken;

use App\Models\CloudProviderToken;
use Illuminate\Http\Client\Response;
use Illuminate\Support\Facades\Http;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The "Validate" button of a saved cloud provider token: asks the provider whether it accepts the token and writes
 * the audit log entry. Livewire\Security\CloudProviderToken\Show and Web\Security\CloudTokenController use it after
 * they authorize `view`.
 */
class CheckCloudProviderToken
{
    use AsAction;

    public function handle(CloudProviderToken $cloudProviderToken): bool
    {
        $isValid = match ($cloudProviderToken->provider) {
            'hetzner' => $this->accepts(fn () => Http::withToken($cloudProviderToken->token)->timeout(10)->get('https://api.hetzner.cloud/v1/servers?per_page=1')),
            'digitalocean' => $this->accepts(fn () => Http::withToken($cloudProviderToken->token)->timeout(10)->get('https://api.digitalocean.com/v2/account')),
            'vultr' => $this->accepts(fn () => Http::withToken($cloudProviderToken->token)->timeout(10)->get('https://api.vultr.com/v2/account')),
            'hostinger' => $this->accepts(fn () => Http::withToken($cloudProviderToken->token)->acceptJson()->timeout(10)->get('https://developers.hostinger.com/api/vps/v1/virtual-machines')),
            default => false,
        };

        auditLog('ui.cloud_token.validated', [
            'team_id' => $cloudProviderToken->team_id,
            'cloud_token_uuid' => $cloudProviderToken->uuid,
            'cloud_token_name' => $cloudProviderToken->name,
            'provider' => $cloudProviderToken->provider,
            'valid' => $isValid,
        ]);

        return $isValid;
    }

    /**
     * The name of the provider in messages.
     */
    public static function providerName(string $provider): string
    {
        return match ($provider) {
            'digitalocean' => 'DigitalOcean',
            'vultr' => 'Vultr',
            'hostinger' => 'Hostinger',
            default => 'Hetzner',
        };
    }

    /**
     * The toast of the result: [type, message].
     *
     * @return array{0: 'success'|'error', 1: string}
     */
    public static function resultToast(string $provider, bool $isValid): array
    {
        $providerName = self::providerName($provider);

        return $isValid
            ? ['success', "{$providerName} token is valid."]
            : ['error', "{$providerName} token validation failed. Please check the token."];
    }

    /**
     * @param  callable(): Response  $request
     */
    private function accepts(callable $request): bool
    {
        try {
            return $request()->successful();
        } catch (\Throwable) {
            return false;
        }
    }
}
