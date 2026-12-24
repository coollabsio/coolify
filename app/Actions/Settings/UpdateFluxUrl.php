<?php

namespace App\Actions\Settings;

use App\Actions\Sentinel\FluxRuntime;
use App\Actions\Sentinel\RenewFluxCertificate;
use App\Actions\Sentinel\ResolveFluxPublicUrl;
use App\Models\FluxCertificate;
use App\Models\InstanceSettings;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the host and port that Nodes use to reach Flux. A new host needs a Flux certificate for it, so Flux restarts.
 * While Flux is down, it gets the certificate when it starts (FluxRuntime). Livewire\Settings\Advanced and its Svelte
 * version (Web\Settings\AdvancedController) use it. The caller authorizes.
 */
class UpdateFluxUrl
{
    use AsAction;

    /**
     * @param  string|null  $host  as normalizeHost() returns it
     * @return string the text of the success toast
     *
     * @throws ValidationException
     */
    public function handle(InstanceSettings $settings, ?string $host, ?string $port): string
    {
        Validator::make(['flux_host' => $host, 'flux_port' => filled($port) ? $port : null], self::rules())->validate();

        $settings->flux_host = $host;
        $settings->flux_port = filled($port) ? (int) $port : null;
        UpdateAdvancedSettings::saveAndAudit($settings);

        $identities = (new ResolveFluxPublicUrl)->certificateIdentities();
        $active = FluxCertificate::query()->where('state', 'active')->first();
        if ($active !== null && ! in_array($identities[0], $active->identities, true) && FluxRuntime::shouldRun()) {
            RenewFluxCertificate::run(null, true, null, $identities);

            return 'Flux URL saved. Flux restarted with a certificate for '.$identities[0].'.';
        }

        return 'Flux URL saved.';
    }

    public static function normalizeHost(?string $host): ?string
    {
        return filled($host) ? strtolower(trim($host)) : null;
    }

    /**
     * The state of the Flux URL that the page shows.
     *
     * @return array{fluxUrl: string|null, fluxDefaultHost: string|null, fluxUrlFromEnvironment: bool}
     */
    public static function pageData(): array
    {
        return [
            'fluxUrl' => rescue(fn () => (new ResolveFluxPublicUrl)->resolve(), null, report: false),
            'fluxDefaultHost' => ResolveFluxPublicUrl::defaultHost(),
            'fluxUrlFromEnvironment' => filled(config('constants.flux.public_url')),
        ];
    }

    /**
     * @return array<string, array<int, mixed>>
     */
    private static function rules(): array
    {
        return [
            'flux_host' => ['nullable', 'string', 'max:253', function (string $attribute, string $value, \Closure $fail): void {
                $isHostname = filter_var($value, FILTER_VALIDATE_DOMAIN, FILTER_FLAG_HOSTNAME) !== false && ! preg_match('/^[\d.]+$/D', $value);
                if (filter_var($value, FILTER_VALIDATE_IP) === false && ! $isHostname) {
                    $fail('Use a DNS name or an IP address without a scheme or port.');
                }
            }],
            'flux_port' => ['nullable', 'integer', 'min:1', 'max:65535'],
        ];
    }
}
