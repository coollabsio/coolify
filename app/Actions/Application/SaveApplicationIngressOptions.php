<?php

namespace App\Actions\Application;

use App\Enums\HttpBasicAuthHashAlgorithm;
use App\Enums\ProxyTypes;
use App\Models\Application;
use App\Models\ServerSetting;
use App\Models\User;
use App\Services\ProjectConfig\ManagedResources;
use App\Traits\AuditsApplicationSettings;
use Exception;
use Illuminate\Support\Arr;
use Throwable;

/**
 * The Ingress options of the Domains page of an application: basic auth, the IP allowlist, compression, and path
 * prefixes (the certificate resolver is in SaveApplicationCertificateResolver). Used by Livewire
 * Project\Application\IngressOptions and the Svelte section (Sections\Domains\IngressOptionsController). The caller authorizes
 * `update` and validates the values with rules() and messages(). Each save regenerates the proxy labels when Coolify
 * manages them.
 */
class SaveApplicationIngressOptions
{
    use AuditsApplicationSettings;

    public const BASIC_AUTH_FIELDS = [
        'isHttpBasicAuthEnabled',
        'httpBasicAuthUsername',
        'httpBasicAuthPassword',
        'httpBasicAuthHashAlgorithm',
        'httpBasicAuthBcryptCost',
        'httpBasicAuthArgon2idMemoryCost',
        'httpBasicAuthArgon2idTimeCost',
    ];

    /**
     * @param  list<string>  $fields
     * @return array<string, mixed>
     */
    public static function rules(Application $application, array $fields): array
    {
        return Arr::only([
            ...Arr::only(ValidateApplicationGeneralSettings::rules($application, []), array_keys(FillApplicationGeneralSettings::INGRESS_COLUMNS)),
            'isGzipEnabled' => 'boolean',
            'isStripprefixEnabled' => 'boolean',
        ], $fields);
    }

    /**
     * @return array<string, string>
     */
    public static function messages(): array
    {
        return ValidateApplicationGeneralSettings::messages();
    }

    /**
     * The values of the form. The password can embed a credential, so only users who can update the application get it.
     *
     * @return array{isHttpBasicAuthEnabled: bool, httpBasicAuthUsername: ?string, httpBasicAuthPassword: ?string, httpBasicAuthHashAlgorithm: string, httpBasicAuthBcryptCost: int, httpBasicAuthArgon2idMemoryCost: int, httpBasicAuthArgon2idTimeCost: int, ipAllowlist: ?string, isGzipEnabled: bool, isStripprefixEnabled: bool, certificateResolverMode: string, certificateResolverName: ?string}
     */
    public static function fields(Application $application, ?User $user): array
    {
        $resolver = SaveApplicationAdvancedSettings::fields($application);

        return [
            'isHttpBasicAuthEnabled' => (bool) $application->is_http_basic_auth_enabled,
            'httpBasicAuthUsername' => $application->http_basic_auth_username,
            'httpBasicAuthPassword' => ManagedResources::canUpdateIgnoringFile($user, $application) ? $application->http_basic_auth_password : null,
            'httpBasicAuthHashAlgorithm' => ($application->usesArgon2idBasicAuth() ? HttpBasicAuthHashAlgorithm::ARGON2ID : HttpBasicAuthHashAlgorithm::BCRYPT)->value,
            'httpBasicAuthBcryptCost' => (int) $application->http_basic_auth_bcrypt_cost,
            'httpBasicAuthArgon2idMemoryCost' => (int) $application->http_basic_auth_argon2id_memory_cost,
            'httpBasicAuthArgon2idTimeCost' => (int) $application->http_basic_auth_argon2id_time_cost,
            // The model stores the entries separated by commas; the field shows one entry on each line.
            'ipAllowlist' => filled($application->ip_allowlist) ? str_replace(',', "\n", $application->ip_allowlist) : null,
            'isGzipEnabled' => $application->isGzipEnabled(),
            'isStripprefixEnabled' => $application->isStripprefixEnabled(),
            'certificateResolverMode' => $resolver['certificateResolverMode'],
            'certificateResolverName' => $resolver['certificateResolverName'],
        ];
    }

    /**
     * What the section shows besides the form values.
     *
     * @return array{isTraefikProxy: bool, serverCertificateResolver: string, labelsManagedByCoolify: bool, isCompose: bool, supportsArgon2id: bool, argon2idDescription: string}
     */
    public static function viewData(Application $application): array
    {
        $server = data_get($application, 'destination.server');
        $supportsArgon2id = (bool) $server?->caddySupportsArgon2idBasicAuth();

        return [
            'isTraefikProxy' => $server?->proxyType() === ProxyTypes::TRAEFIK->value,
            'serverCertificateResolver' => $server?->traefikCertificateResolver() ?? ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_NONE,
            'labelsManagedByCoolify' => (bool) $application->settings->is_container_label_readonly_enabled,
            'isCompose' => $application->build_pack === 'dockercompose',
            'supportsArgon2id' => $supportsArgon2id,
            'argon2idDescription' => match (true) {
                $supportsArgon2id => 'Memory-hard, more resistant to cracking',
                $server?->proxyType() === ProxyTypes::CADDY->value => 'Needs Caddy 2.11 or newer on this server',
                default => 'Only supported by the Caddy proxy',
            },
        ];
    }

    /**
     * Saves the method, the credentials, and the password hashing of HTTP basic auth.
     *
     * @param  array<string, mixed>  $values  The validated BASIC_AUTH_FIELDS.
     *
     * @throws Exception When the server cannot check Argon2id hashes
     */
    public function saveBasicAuth(Application $application, array $values): void
    {
        if ($values['httpBasicAuthHashAlgorithm'] === HttpBasicAuthHashAlgorithm::ARGON2ID->value && ! $application->destination->server->caddySupportsArgon2idBasicAuth()) {
            throw new Exception('Argon2id needs a server that runs the Caddy proxy, version 2.11 or newer.');
        }

        $this->saveColumns($application, self::BASIC_AUTH_FIELDS, $values);
    }

    /**
     * Saves the IP allowlist. The model stores the entries normalized and separated by commas.
     */
    public function saveIpAllowlist(Application $application, ?string $ipAllowlist): void
    {
        $this->saveColumns($application, ['ipAllowlist'], ['ipAllowlist' => $ipAllowlist]);
    }

    /**
     * Saves compression and path prefix stripping.
     */
    public function saveProxyOptions(Application $application, bool $isGzipEnabled, bool $isStripprefixEnabled): void
    {
        $application->settings->is_gzip_enabled = $isGzipEnabled;
        $application->settings->is_stripprefix_enabled = $isStripprefixEnabled;
        $changedFields = auditChangedFields($application->settings);
        $this->saveApplicationSettingsWithAudit($application);
        if ($changedFields === []) {
            return;
        }

        if ($application->build_pack === 'dockercompose') {
            if ($application->settings->is_raw_compose_deployment_enabled) {
                $application->oldRawParser();
            } else {
                $application->parse();
            }
        }
        SaveApplicationAdvancedSettings::resetDefaultLabels($application);
    }

    /**
     * @param  list<string>  $fields
     * @param  array<string, mixed>  $values
     */
    private function saveColumns(Application $application, array $fields, array $values): void
    {
        try {
            foreach ($fields as $field) {
                $application->{FillApplicationGeneralSettings::INGRESS_COLUMNS[$field]} = $values[$field];
            }
            $application->save();
            SaveApplicationAdvancedSettings::resetDefaultLabels($application);
        } catch (Throwable $e) {
            // Remove rejected values from the model, so a later action cannot save them.
            $application->refresh();

            throw $e;
        }
        $application->refresh();
    }
}
