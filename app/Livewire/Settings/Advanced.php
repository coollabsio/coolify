<?php

namespace App\Livewire\Settings;

use App\Actions\Sentinel\FluxRuntime;
use App\Actions\Sentinel\RenewFluxCertificate;
use App\Actions\Sentinel\ResolveFluxPublicUrl;
use App\Actions\Sentinel\RestartFlux;
use App\Actions\Settings\UpdateAdvancedSettings;
use App\Models\FluxCertificate;
use App\Models\InstanceSettings;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Advanced extends Component
{
    use AuthorizesRequests;

    public InstanceSettings $settings;

    #[Validate('boolean')]
    public bool $is_registration_enabled;

    #[Validate('boolean')]
    public bool $disable_registration_when_oauth_enabled;

    #[Validate('boolean')]
    public bool $do_not_track;

    #[Validate('boolean')]
    public bool $is_dns_validation_enabled;

    public ?string $custom_dns_servers = null;

    #[Validate('boolean')]
    public bool $is_api_enabled;

    public ?string $allowed_ips = null;

    public ?string $trusted_proxies = null;

    #[Validate('boolean')]
    public bool $is_sponsorship_popup_enabled;

    #[Validate('boolean')]
    public bool $disable_two_step_confirmation;

    #[Validate('boolean')]
    public bool $is_passkey_enabled;

    #[Validate('boolean')]
    public bool $is_wire_navigate_enabled;

    #[Validate('boolean')]
    public bool $is_mcp_server_enabled;

    public bool $is_nodes_enabled = false;

    public ?string $flux_host = null;

    public ?string $flux_port = null;

    #[Validate('boolean')]
    public bool $is_terminal_api_enabled;

    public ?string $webhook_allowed_internal_hosts = null;

    #[Validate('boolean')]
    public bool $webhook_allow_localhost;

    public ?string $domain_connect_private_key = null;

    public string $avatar_storage = 'local';

    public ?string $image_cdn_url = null;

    public array $avatar_storage_options = [];

    public string $file_download_storage = 'stream';

    public string $upload_storage = 'local';

    public int $server_validation_rate_limit_seconds = 600;

    public int $server_validation_max_failures_per_ip = 10;

    public int $server_validation_max_failures_per_team = 30;

    public function rules()
    {
        return UpdateAdvancedSettings::rules();
    }

    public function mount()
    {
        if (! isInstanceAdmin()) {
            return redirect()->route('dashboard');
        }
        $this->settings = instanceSettings();
        $this->custom_dns_servers = $this->settings->custom_dns_servers;
        $this->allowed_ips = $this->settings->allowed_ips;
        $this->trusted_proxies = $this->settings->trusted_proxies;
        $this->do_not_track = $this->settings->do_not_track;
        $this->is_registration_enabled = $this->settings->is_registration_enabled;
        $this->disable_registration_when_oauth_enabled = $this->settings->disable_registration_when_oauth_enabled;
        $this->is_dns_validation_enabled = $this->settings->is_dns_validation_enabled;
        $this->is_api_enabled = $this->settings->is_api_enabled;
        $this->disable_two_step_confirmation = $this->settings->disable_two_step_confirmation;
        $this->is_passkey_enabled = $this->settings->is_passkey_enabled ?? true;
        $this->is_sponsorship_popup_enabled = $this->settings->is_sponsorship_popup_enabled;
        $this->is_wire_navigate_enabled = $this->settings->is_wire_navigate_enabled ?? true;
        $this->is_mcp_server_enabled = $this->settings->is_mcp_server_enabled ?? false;
        $this->is_nodes_enabled = (bool) $this->settings->is_nodes_enabled;
        $this->flux_host = $this->settings->flux_host;
        $this->flux_port = $this->settings->flux_port === null ? null : (string) $this->settings->flux_port;
        $this->is_terminal_api_enabled = $this->settings->is_terminal_api_enabled ?? false;
        $this->webhook_allowed_internal_hosts = collect($this->settings->webhook_allowed_internal_hosts ?? [])->implode(',');
        $this->webhook_allow_localhost = $this->settings->webhook_allow_localhost ?? false;
        // Do not prefill the secret into the form; only update when the admin pastes a new value.
        $this->domain_connect_private_key = null;
        $this->avatar_storage = UpdateAdvancedSettings::avatarStorageValue($this->settings);
        $this->image_cdn_url = $this->settings->image_cdn_url;
        $this->server_validation_rate_limit_seconds = $this->settings->server_validation_rate_limit_seconds;
        $this->server_validation_max_failures_per_ip = $this->settings->server_validation_max_failures_per_ip;
        $this->server_validation_max_failures_per_team = $this->settings->server_validation_max_failures_per_team;
        $this->avatar_storage_options = UpdateAdvancedSettings::storageOptions();
        $this->file_download_storage = UpdateAdvancedSettings::fileDownloadStorageValue($this->settings);
        $this->upload_storage = UpdateAdvancedSettings::uploadStorageValue($this->settings);
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->settings);
            $this->validate();

            $this->custom_dns_servers = UpdateAdvancedSettings::normalizeCustomDnsServers($this->custom_dns_servers);

            // Handle allowed IPs with subnet support and 0.0.0.0 special case
            $this->allowed_ips = UpdateAdvancedSettings::trimAllowedIps($this->allowed_ips);
            $this->allowed_ips = UpdateAdvancedSettings::normalizeAllowedIps($this->allowed_ips);

            $webhookAllowedInternalHosts = UpdateAdvancedSettings::normalizeWebhookAllowedInternalHosts($this->webhook_allowed_internal_hosts);
            $this->webhook_allowed_internal_hosts = implode(',', $webhookAllowedInternalHosts);

            if (isCloud()) {
                $this->settings->server_validation_rate_limit_seconds = $this->server_validation_rate_limit_seconds;
                $this->settings->server_validation_max_failures_per_ip = $this->server_validation_max_failures_per_ip;
                $this->settings->server_validation_max_failures_per_team = $this->server_validation_max_failures_per_team;
            }

            if (isCloud() && filled($this->domain_connect_private_key)) {
                $this->settings->domain_connect_private_key = UpdateAdvancedSettings::normalizeDomainConnectPrivateKey($this->domain_connect_private_key);
                $this->domain_connect_private_key = null;
            }

            $this->instantSave($webhookAllowedInternalHosts);
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    /**
     * @param  array<int, string>|null  $webhookAllowedInternalHosts
     */
    public function instantSave(?array $webhookAllowedInternalHosts = null)
    {
        try {
            $this->authorize('update', $this->settings);
            $message = UpdateAdvancedSettings::allowedIpsError($this->allowed_ips);
            if ($message !== null) {
                $this->addError('allowed_ips', $message);
                $this->dispatch('error', $message);

                return;
            }
            // Listboxes save without submit, so an unchecked typed value must never be stored.
            try {
                $this->trusted_proxies = UpdateAdvancedSettings::normalizeTrustedProxies($this->trusted_proxies);
            } catch (\InvalidArgumentException $e) {
                $this->dispatch('error', $e->getMessage());

                return;
            }
            UpdateAdvancedSettings::fill($this->settings, [
                'is_registration_enabled' => $this->is_registration_enabled,
                'disable_registration_when_oauth_enabled' => $this->disable_registration_when_oauth_enabled,
                'do_not_track' => $this->do_not_track,
                'is_dns_validation_enabled' => $this->is_dns_validation_enabled,
                'custom_dns_servers' => $this->custom_dns_servers,
                'is_api_enabled' => $this->is_api_enabled,
                'allowed_ips' => $this->allowed_ips,
                'trusted_proxies' => $this->trusted_proxies,
                'is_sponsorship_popup_enabled' => $this->is_sponsorship_popup_enabled,
                'disable_two_step_confirmation' => $this->disable_two_step_confirmation,
                'is_passkey_enabled' => $this->is_passkey_enabled,
                'is_wire_navigate_enabled' => $this->is_wire_navigate_enabled,
                'is_mcp_server_enabled' => $this->is_mcp_server_enabled,
                'is_terminal_api_enabled' => $this->is_terminal_api_enabled,
                'webhook_allow_localhost' => $this->webhook_allow_localhost,
                'image_cdn_url' => $this->image_cdn_url,
            ], $webhookAllowedInternalHosts);
            $this->saveAvatarStorageSetting();
            $this->saveFileDownloadStorageSetting();
            $bucketProblems = $this->saveUploadStorageSetting();
            $this->saveAndAudit();
            $this->dispatch('success', 'Settings updated!');
            foreach ($bucketProblems as $problem) {
                $this->dispatch('warning', $problem);
            }
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    private function saveAvatarStorageSetting(): void
    {
        UpdateAdvancedSettings::applyAvatarStorage($this->settings, $this->avatar_storage);
    }

    /**
     * On a refused storage, the listbox goes back to the saved method ("stream" for a storage that is not available).
     */
    private function saveFileDownloadStorageSetting(): void
    {
        try {
            UpdateAdvancedSettings::applyFileDownloadStorage($this->settings, $this->file_download_storage);
        } catch (\InvalidArgumentException $e) {
            $this->file_download_storage = 'stream';
            throw $e;
        } catch (\RuntimeException $e) {
            $this->file_download_storage = UpdateAdvancedSettings::fileDownloadStorageValue($this->settings);
            throw $e;
        }
    }

    /**
     * Turning Nodes off hides the cluster pages and blocks new cluster work. Existing Nodes stay connected
     * (see nodesInUse()), so their workloads keep running. The page reloads so the navigation follows the setting.
     */
    public function saveNodesEnabled(): void
    {
        try {
            $this->authorize('update', $this->settings);
            $this->validateOnly('is_nodes_enabled', ['is_nodes_enabled' => 'boolean']);
            $this->settings->is_nodes_enabled = $this->is_nodes_enabled;
            $this->saveAndAudit();
            if (FluxRuntime::shouldRun()) {
                rescue(fn () => RestartFlux::run(restart: false));
            }
            $this->redirectRoute('settings.advanced', navigate: false);
        } catch (\Exception $e) {
            handleError($e, $this);
        }
    }

    /**
     * The host and port that Nodes use to reach Flux. A new host needs a Flux certificate for it, so Flux restarts.
     * While Flux is down, it gets the certificate when it starts (FluxRuntime).
     */
    public function saveFluxUrl(): void
    {
        try {
            $this->authorize('update', $this->settings);
            $this->flux_host = filled($this->flux_host) ? strtolower(trim($this->flux_host)) : null;
            $this->validate([
                'flux_host' => ['nullable', 'string', 'max:253', function (string $attribute, string $value, \Closure $fail): void {
                    $isHostname = filter_var($value, FILTER_VALIDATE_DOMAIN, FILTER_FLAG_HOSTNAME) !== false && ! preg_match('/^[\d.]+$/D', $value);
                    if (filter_var($value, FILTER_VALIDATE_IP) === false && ! $isHostname) {
                        $fail('Use a DNS name or an IP address without a scheme or port.');
                    }
                }],
                'flux_port' => ['nullable', 'integer', 'min:1', 'max:65535'],
            ]);
            $this->settings->flux_host = $this->flux_host;
            $this->settings->flux_port = filled($this->flux_port) ? (int) $this->flux_port : null;
            $this->saveAndAudit();

            $identities = (new ResolveFluxPublicUrl)->certificateIdentities();
            $active = FluxCertificate::query()->where('state', 'active')->first();
            if ($active !== null && ! in_array($identities[0], $active->identities, true) && FluxRuntime::shouldRun()) {
                RenewFluxCertificate::run(null, true, null, $identities);
                $this->dispatch('success', 'Flux URL saved. Flux restarted with a certificate for '.$identities[0].'.');

                return;
            }
            $this->dispatch('success', 'Flux URL saved.');
        } catch (\Exception $e) {
            handleError($e, $this);
        }
    }

    /**
     * Selecting a storage adds the CORS rule for browser uploads and an auto-delete lifecycle rule to its bucket.
     * The setting is refused when the bucket is listable by anonymous users, because it holds uploaded files such as database backups.
     *
     * @return list<string> Bucket rules that Coolify could not add; the admin must add them.
     */
    private function saveUploadStorageSetting(): array
    {
        $previous = UpdateAdvancedSettings::uploadStorageValue($this->settings);
        try {
            return UpdateAdvancedSettings::applyUploadStorage($this->settings, $this->upload_storage);
        } catch (\InvalidArgumentException|\RuntimeException $e) {
            $this->upload_storage = $previous;
            throw $e;
        }
    }

    public function clearDomainConnectPrivateKey(): void
    {
        try {
            if (! isCloud()) {
                return;
            }
            $this->authorize('update', $this->settings);
            $this->settings->domain_connect_private_key = null;
            $this->saveAndAudit();
            $this->domain_connect_private_key = null;
            $this->dispatch('success', 'Domain Connect private key removed.');
        } catch (\Exception $e) {
            handleError($e, $this);
        }
    }

    private function saveAndAudit(): void
    {
        UpdateAdvancedSettings::saveAndAudit($this->settings);
    }

    public function render()
    {
        return view('livewire.settings.advanced', [
            'fluxUrl' => rescue(fn () => (new ResolveFluxPublicUrl)->resolve(), null, report: false),
            'fluxDefaultHost' => ResolveFluxPublicUrl::defaultHost(),
            'fluxUrlFromEnvironment' => filled(config('constants.flux.public_url')),
        ]);
    }
}
