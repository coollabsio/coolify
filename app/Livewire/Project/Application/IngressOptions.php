<?php

namespace App\Livewire\Project\Application;

use App\Enums\HttpBasicAuthHashAlgorithm;
use App\Enums\ProxyTypes;
use App\Livewire\Project\Shared\ConfigurationChecker;
use App\Models\Application;
use App\Models\ServerSetting;
use App\Rules\ValidIpAllowlist;
use App\Services\ProjectConfig\ManagedResources;
use App\Traits\AuditsApplicationSettings;
use Exception;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Livewire\Component;

/**
 * Settings of the proxy that apply to all domains of an application: basic auth, the IP allowlist,
 * compression, path prefixes, and the Traefik certificate resolver. They change the generated proxy labels.
 */
class IngressOptions extends Component
{
    use AuditsApplicationSettings;
    use AuthorizesRequests;

    public Application $application;

    public bool $isHttpBasicAuthEnabled = false;

    public ?string $httpBasicAuthUsername = null;

    public ?string $httpBasicAuthPassword = null;

    public string $httpBasicAuthHashAlgorithm = HttpBasicAuthHashAlgorithm::BCRYPT->value;

    public int $httpBasicAuthBcryptCost = 10;

    public int $httpBasicAuthArgon2idMemoryCost = 65536;

    public int $httpBasicAuthArgon2idTimeCost = 4;

    public ?string $ipAllowlist = null;

    public bool $isGzipEnabled = true;

    public bool $isStripprefixEnabled = true;

    /** One of "server" (use the server setting), "none" (no resolver), or "custom". */
    public string $certificateResolverMode = 'server';

    public ?string $certificateResolverName = null;

    /**
     * @return array<string, mixed>
     */
    protected function rules(): array
    {
        return [
            'isHttpBasicAuthEnabled' => 'boolean|required',
            'httpBasicAuthUsername' => 'string|nullable',
            // bcrypt ignores everything after 72 bytes. Labels for Traefik always use bcrypt and are also generated on
            // Caddy servers when "Labels for all supported proxies" is selected, so that the proxy can be switched easily.
            'httpBasicAuthPassword' => 'string|nullable|max:72',
            'httpBasicAuthHashAlgorithm' => ['required', Rule::enum(HttpBasicAuthHashAlgorithm::class)],
            'httpBasicAuthBcryptCost' => 'required|integer|min:4|max:14',
            'httpBasicAuthArgon2idMemoryCost' => 'required|integer|min:8192|max:262144',
            'httpBasicAuthArgon2idTimeCost' => 'required|integer|min:1|max:12',
            'ipAllowlist' => ['nullable', 'string', new ValidIpAllowlist],
            'isGzipEnabled' => 'boolean',
            'isStripprefixEnabled' => 'boolean',
        ];
    }

    /**
     * @return array<string, string>
     */
    protected function messages(): array
    {
        return [
            'isHttpBasicAuthEnabled.required' => 'The HTTP Basic Auth setting is required.',
            'isHttpBasicAuthEnabled.boolean' => 'The HTTP Basic Auth setting must be true or false.',
        ];
    }

    public function mount(): void
    {
        $this->syncFromModel();
    }

    private function syncFromModel(): void
    {
        // The password can embed a credential, so only users who can update the application get it.
        $canViewSecrets = ManagedResources::canUpdateIgnoringFile(auth()->user(), $this->application);

        $this->isHttpBasicAuthEnabled = (bool) $this->application->is_http_basic_auth_enabled;
        $this->httpBasicAuthUsername = $this->application->http_basic_auth_username;
        $this->httpBasicAuthPassword = $canViewSecrets ? $this->application->http_basic_auth_password : null;
        $this->httpBasicAuthHashAlgorithm = ($this->application->usesArgon2idBasicAuth() ? HttpBasicAuthHashAlgorithm::ARGON2ID : HttpBasicAuthHashAlgorithm::BCRYPT)->value;
        $this->httpBasicAuthBcryptCost = $this->application->http_basic_auth_bcrypt_cost;
        $this->httpBasicAuthArgon2idMemoryCost = $this->application->http_basic_auth_argon2id_memory_cost;
        $this->httpBasicAuthArgon2idTimeCost = $this->application->http_basic_auth_argon2id_time_cost;

        $this->ipAllowlist = $this->allowlistLines();
        $this->isGzipEnabled = $this->application->isGzipEnabled();
        $this->isStripprefixEnabled = $this->application->isStripprefixEnabled();
        $this->syncCertificateResolverFromModel();
    }

    /**
     * The model stores the entries separated by commas; the field shows one entry on each line.
     */
    private function allowlistLines(): ?string
    {
        return filled($this->application->ip_allowlist) ? str_replace(',', "\n", $this->application->ip_allowlist) : null;
    }

    private function syncCertificateResolverFromModel(): void
    {
        $resolver = $this->application->settings->traefik_certificate_resolver;

        $this->certificateResolverMode = match (true) {
            blank($resolver) => 'server',
            $resolver === ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_NONE => 'none',
            default => 'custom',
        };
        $this->certificateResolverName = $this->certificateResolverMode === 'custom' ? $resolver : null;
    }

    /**
     * Saves the method, the credentials, and the password hashing of HTTP basic auth.
     */
    public function saveBasicAuth()
    {
        try {
            $this->authorize('update', $this->application);
            $this->validate(collect($this->rules())->only([
                'isHttpBasicAuthEnabled',
                'httpBasicAuthUsername',
                'httpBasicAuthPassword',
                'httpBasicAuthHashAlgorithm',
                'httpBasicAuthBcryptCost',
                'httpBasicAuthArgon2idMemoryCost',
                'httpBasicAuthArgon2idTimeCost',
            ])->all());
            if ($this->httpBasicAuthHashAlgorithm === HttpBasicAuthHashAlgorithm::ARGON2ID->value && ! $this->application->destination->server->caddySupportsArgon2idBasicAuth()) {
                throw new Exception('Argon2id needs a server that runs the Caddy proxy, version 2.11 or newer.');
            }

            $this->application->is_http_basic_auth_enabled = $this->isHttpBasicAuthEnabled;
            $this->application->http_basic_auth_username = $this->httpBasicAuthUsername;
            $this->application->http_basic_auth_password = $this->httpBasicAuthPassword;
            $this->application->http_basic_auth_hash_algorithm = $this->httpBasicAuthHashAlgorithm;
            $this->application->http_basic_auth_bcrypt_cost = $this->httpBasicAuthBcryptCost;
            $this->application->http_basic_auth_argon2id_memory_cost = $this->httpBasicAuthArgon2idMemoryCost;
            $this->application->http_basic_auth_argon2id_time_cost = $this->httpBasicAuthArgon2idTimeCost;
            $this->application->save();

            $this->resetDefaultLabels();
            $this->application->refresh();
            $this->syncFromModel();

            $this->dispatch('success', 'Settings saved.');
            $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        } catch (\Throwable $e) {
            // Remove rejected values from the model, so a later action cannot save them. The form keeps the typed values.
            $this->application->refresh();

            return handleError($e, $this);
        }
    }

    /**
     * Saves the IP allowlist. The model stores the entries normalized and separated by commas.
     */
    public function saveIpAllowlist()
    {
        try {
            $this->authorize('update', $this->application);
            $this->validate(collect($this->rules())->only(['ipAllowlist'])->all());

            $this->application->ip_allowlist = $this->ipAllowlist;
            $this->application->save();

            $this->resetDefaultLabels();
            $this->application->refresh();
            $this->ipAllowlist = $this->allowlistLines();

            $this->dispatch('success', 'Settings saved.');
            $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        } catch (\Throwable $e) {
            $this->application->refresh();

            return handleError($e, $this);
        }
    }

    /**
     * Saves compression and path prefix stripping.
     */
    public function saveProxyOptions()
    {
        try {
            $this->authorize('update', $this->application);
            $this->validate(collect($this->rules())->only(['isGzipEnabled', 'isStripprefixEnabled'])->all());

            $this->application->settings->is_gzip_enabled = $this->isGzipEnabled;
            $this->application->settings->is_stripprefix_enabled = $this->isStripprefixEnabled;
            $changedFields = auditChangedFields($this->application->settings);
            $this->saveApplicationSettingsWithAudit($this->application);

            if ($changedFields !== []) {
                if ($this->application->build_pack === 'dockercompose') {
                    if ($this->application->settings->is_raw_compose_deployment_enabled) {
                        $this->application->oldRawParser();
                    } else {
                        $this->application->parse();
                    }
                }
                $this->resetDefaultLabels();
            }

            $this->dispatch('success', 'Settings saved.');
            $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Listbox change: "custom" waits for a resolver name before it saves.
     */
    public function saveCertificateResolverMode()
    {
        if ($this->certificateResolverMode === 'custom' && blank($this->certificateResolverName)) {
            $this->resetErrorBag('certificateResolverName');

            return;
        }

        return $this->saveCertificateResolver();
    }

    public function saveCertificateResolver()
    {
        try {
            $this->authorize('update', $this->application);

            $this->validate([
                'certificateResolverMode' => ['required', Rule::in(['server', 'none', 'custom'])],
                'certificateResolverName' => [
                    'exclude_unless:certificateResolverMode,custom',
                    'required',
                    'string',
                    'max:255',
                    'regex:'.ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_PATTERN,
                    Rule::notIn([ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_NONE]),
                ],
            ], [
                'certificateResolverName.regex' => 'The resolver name may only contain letters, numbers, hyphens, and underscores.',
                'certificateResolverName.not_in' => 'Choose "None" instead of a custom resolver named "none".',
            ], [
                'certificateResolverName' => 'resolver name',
            ]);

            $this->application->settings->traefik_certificate_resolver = match ($this->certificateResolverMode) {
                'none' => ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_NONE,
                'custom' => $this->certificateResolverName,
                default => null,
            };
            $changedFields = auditChangedFields($this->application->settings);
            $this->saveApplicationSettingsWithAudit($this->application);
            $this->syncCertificateResolverFromModel();

            if (in_array('traefik_certificate_resolver', $changedFields, true)) {
                $this->resetDefaultLabels();
            }

            $this->dispatch('success', 'Certificate resolver saved.');
            $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Regenerates the proxy labels, but only when Coolify manages them.
     */
    private function resetDefaultLabels(): void
    {
        if ($this->application->settings->is_container_label_readonly_enabled === false) {
            return;
        }
        $customLabels = str(implode('|coolify|', generateLabelsApplication($this->application)))->replace('|coolify|', "\n");
        $this->application->custom_labels = base64_encode($customLabels);
        $this->application->save();
    }

    public function render(): View
    {
        $server = data_get($this->application, 'destination.server');

        return view('livewire.project.application.ingress-options', [
            'server' => $server,
            'isTraefikProxy' => $server?->proxyType() === ProxyTypes::TRAEFIK->value,
            'serverCertificateResolver' => $server?->traefikCertificateResolver() ?? ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_NONE,
            'labelsManagedByCoolify' => (bool) $this->application->settings->is_container_label_readonly_enabled,
            'isCompose' => $this->application->build_pack === 'dockercompose',
        ]);
    }
}
