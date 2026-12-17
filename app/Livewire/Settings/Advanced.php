<?php

namespace App\Livewire\Settings;

use App\Actions\Sentinel\FluxRuntime;
use App\Actions\Sentinel\RenewFluxCertificate;
use App\Actions\Sentinel\ResolveFluxPublicUrl;
use App\Actions\Sentinel\RestartFlux;
use App\Models\FluxCertificate;
use App\Models\InstanceSettings;
use App\Models\S3Storage;
use App\Rules\ValidDnsServers;
use App\Rules\ValidIpOrCidr;
use App\Services\FileDownloadStorageService;
use App\Services\UploadStorageService;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Validator;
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
        return [
            'is_registration_enabled' => 'boolean',
            'disable_registration_when_oauth_enabled' => 'boolean',
            'do_not_track' => 'boolean',
            'is_dns_validation_enabled' => 'boolean',
            'custom_dns_servers' => ['nullable', 'string', new ValidDnsServers],
            'is_api_enabled' => 'boolean',
            'allowed_ips' => ['nullable', 'string', new ValidIpOrCidr],
            'trusted_proxies' => 'nullable|string|max:2000',
            'is_sponsorship_popup_enabled' => 'boolean',
            'disable_two_step_confirmation' => 'boolean',
            'is_passkey_enabled' => 'boolean',
            'is_wire_navigate_enabled' => 'boolean',
            'is_mcp_server_enabled' => 'boolean',
            'is_terminal_api_enabled' => 'boolean',
            'webhook_allowed_internal_hosts' => 'nullable|string',
            'webhook_allow_localhost' => 'boolean',
            'domain_connect_private_key' => 'nullable|string',
            'image_cdn_url' => 'nullable|url|max:255',
            'server_validation_rate_limit_seconds' => 'required|integer|min:60|max:86400',
            'server_validation_max_failures_per_ip' => 'required|integer|min:1|max:1000',
            'server_validation_max_failures_per_team' => 'required|integer|min:1|max:10000',
        ];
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
        $this->avatar_storage = $this->settings->avatar_storage_type === 's3' && $this->settings->avatar_s3_storage_id
            ? 's3:'.$this->settings->avatar_s3_storage_id
            : 'local';
        $this->image_cdn_url = $this->settings->image_cdn_url;
        $this->server_validation_rate_limit_seconds = $this->settings->server_validation_rate_limit_seconds;
        $this->server_validation_max_failures_per_ip = $this->settings->server_validation_max_failures_per_ip;
        $this->server_validation_max_failures_per_team = $this->settings->server_validation_max_failures_per_team;
        $this->avatar_storage_options = [
            ['value' => 'local', 'label' => 'Local storage'],
            ...S3Storage::query()
                ->s3Only()
                ->whereTeamId(0)
                ->where('is_usable', true)
                ->orderBy('name')
                ->get(['id', 'name'])
                ->map(fn (S3Storage $storage): array => [
                    'value' => 's3:'.$storage->id,
                    'label' => $storage->name.' (S3)',
                ])->all(),
        ];
        $this->file_download_storage = $this->settings->file_download_s3_storage_id
            ? 's3:'.$this->settings->file_download_s3_storage_id
            : 'stream';
        $this->upload_storage = $this->settings->upload_s3_storage_id
            ? 's3:'.$this->settings->upload_s3_storage_id
            : 'local';
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->settings);
            $this->validate();

            $this->custom_dns_servers = str($this->custom_dns_servers)->replaceEnd(',', '')->trim();
            $this->custom_dns_servers = str($this->custom_dns_servers)->trim()->explode(',')->map(function ($dns) {
                return str($dns)->trim()->lower();
            })->unique()->implode(',');

            // Handle allowed IPs with subnet support and 0.0.0.0 special case
            $this->allowed_ips = str($this->allowed_ips)->replaceEnd(',', '')->trim();

            // Only validate and clean up if we have IPs and it's not 0.0.0.0 (allow all)
            if (! empty($this->allowed_ips) && ! in_array('0.0.0.0', array_map('trim', explode(',', $this->allowed_ips)))) {
                $invalidEntries = [];
                $validEntries = str($this->allowed_ips)->trim()->explode(',')->map(function ($entry) use (&$invalidEntries) {
                    $entry = str($entry)->trim()->toString();

                    if (empty($entry)) {
                        return null;
                    }

                    // Check if it's valid CIDR notation
                    if (str_contains($entry, '/')) {
                        [$ip, $mask] = explode('/', $entry);
                        $isIpv6 = filter_var($ip, FILTER_VALIDATE_IP, FILTER_FLAG_IPV6) !== false;
                        $maxMask = $isIpv6 ? 128 : 32;
                        if (filter_var($ip, FILTER_VALIDATE_IP) && ctype_digit($mask) && $mask >= 0 && $mask <= $maxMask) {
                            return $entry;
                        }
                        $invalidEntries[] = $entry;

                        return null;
                    }

                    // Check if it's a valid IP address
                    if (filter_var($entry, FILTER_VALIDATE_IP)) {
                        return $entry;
                    }

                    $invalidEntries[] = $entry;

                    return null;
                })->filter()->values()->all();

                if (! empty($invalidEntries)) {
                    $this->dispatch('error', 'Invalid IP addresses or subnets: '.implode(', ', $invalidEntries));

                    return;
                }

                if (empty($validEntries)) {
                    $this->dispatch('error', 'No valid IP addresses or subnets provided');

                    return;
                }

                $validEntries = deduplicateAllowlist($validEntries);

                $this->allowed_ips = implode(',', $validEntries);
            }

            $webhookAllowedInternalHosts = $this->normalizeWebhookAllowedInternalHosts();
            if ($webhookAllowedInternalHosts === false) {
                return;
            }

            if (isCloud()) {
                $this->settings->server_validation_rate_limit_seconds = $this->server_validation_rate_limit_seconds;
                $this->settings->server_validation_max_failures_per_ip = $this->server_validation_max_failures_per_ip;
                $this->settings->server_validation_max_failures_per_team = $this->server_validation_max_failures_per_team;
            }

            if (isCloud() && filled($this->domain_connect_private_key)) {
                $this->settings->domain_connect_private_key = $this->normalizeDomainConnectPrivateKey($this->domain_connect_private_key);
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
            $allowedIpsValidator = Validator::make(
                ['allowed_ips' => $this->allowed_ips],
                ['allowed_ips' => $this->rules()['allowed_ips']],
            );
            if ($allowedIpsValidator->fails()) {
                $message = $allowedIpsValidator->errors()->first('allowed_ips');
                $this->addError('allowed_ips', $message);
                $this->dispatch('error', $message);

                return;
            }
            // Listboxes save without submit, so an unchecked typed value must never be stored.
            if (! $this->normalizeTrustedProxies()) {
                return;
            }
            $this->settings->is_registration_enabled = $this->is_registration_enabled;
            $this->settings->disable_registration_when_oauth_enabled = $this->disable_registration_when_oauth_enabled;
            $this->settings->do_not_track = $this->do_not_track;
            $this->settings->is_dns_validation_enabled = $this->is_dns_validation_enabled;
            $this->settings->custom_dns_servers = $this->custom_dns_servers;
            $this->settings->is_api_enabled = $this->is_api_enabled;
            $this->settings->allowed_ips = $this->allowed_ips;
            $this->settings->trusted_proxies = filled($this->trusted_proxies) ? $this->trusted_proxies : null;
            $this->settings->is_sponsorship_popup_enabled = $this->is_sponsorship_popup_enabled;
            $this->settings->disable_two_step_confirmation = $this->disable_two_step_confirmation;
            $this->settings->is_passkey_enabled = $this->is_passkey_enabled;
            $this->settings->is_wire_navigate_enabled = $this->is_wire_navigate_enabled;
            $this->settings->is_mcp_server_enabled = $this->is_mcp_server_enabled;
            $this->settings->is_terminal_api_enabled = $this->is_terminal_api_enabled;
            $this->settings->webhook_allowed_internal_hosts = $webhookAllowedInternalHosts ?? $this->settings->webhook_allowed_internal_hosts ?? [];
            $this->settings->webhook_allow_localhost = $this->webhook_allow_localhost;
            $this->settings->image_cdn_url = filled($this->image_cdn_url) ? rtrim($this->image_cdn_url, '/') : null;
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
        if ($this->avatar_storage === 'local') {
            $this->settings->avatar_storage_type = 'local';
            $this->settings->avatar_s3_storage_id = null;

            return;
        }

        $storageId = (int) str($this->avatar_storage)->after('s3:')->value();
        $storage = S3Storage::query()
            ->s3Only()
            ->whereTeamId(0)
            ->where('is_usable', true)
            ->find($storageId);

        if (! $storage || $this->avatar_storage !== 's3:'.$storage->id) {
            throw new \InvalidArgumentException('The selected avatar storage is not available.');
        }

        $this->settings->avatar_storage_type = 's3';
        $this->settings->avatar_s3_storage_id = $storage->id;
    }

    /**
     * Selecting a storage adds the auto-delete lifecycle rule to its bucket.
     * The setting is refused when the bucket is listable by anonymous users
     * or does not accept the rule.
     */
    private function saveFileDownloadStorageSetting(): void
    {
        if ($this->file_download_storage === 'stream') {
            $this->settings->file_download_s3_storage_id = null;

            return;
        }

        $storageId = (int) str($this->file_download_storage)->after('s3:')->value();
        if ($storageId === $this->settings->file_download_s3_storage_id) {
            return;
        }

        $storage = S3Storage::query()
            ->s3Only()
            ->whereTeamId(0)
            ->where('is_usable', true)
            ->find($storageId);

        if (! $storage || $this->file_download_storage !== 's3:'.$storage->id) {
            $this->file_download_storage = 'stream';
            throw new \InvalidArgumentException('The selected file download storage is not available.');
        }

        try {
            $downloads = app(FileDownloadStorageService::class);
            $downloads->ensureBucketIsPrivate($storage);
            $downloads->ensureLifecycleRule($storage);
        } catch (\RuntimeException $e) {
            $this->file_download_storage = $this->settings->file_download_s3_storage_id
                ? 's3:'.$this->settings->file_download_s3_storage_id
                : 'stream';
            throw $e;
        }

        $this->settings->file_download_s3_storage_id = $storage->id;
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
        if ($this->upload_storage === 'local') {
            $this->settings->upload_s3_storage_id = null;

            return [];
        }

        $storageId = (int) str($this->upload_storage)->after('s3:')->value();
        if ($storageId === $this->settings->upload_s3_storage_id) {
            return [];
        }

        $storage = S3Storage::query()
            ->s3Only()
            ->whereTeamId(0)
            ->where('is_usable', true)
            ->find($storageId);

        $previous = $this->settings->upload_s3_storage_id ? 's3:'.$this->settings->upload_s3_storage_id : 'local';
        if (! $storage || $this->upload_storage !== 's3:'.$storage->id) {
            $this->upload_storage = $previous;
            throw new \InvalidArgumentException('The selected upload storage is not available.');
        }

        try {
            app(FileDownloadStorageService::class)->ensureBucketIsPrivate($storage);
        } catch (\RuntimeException $e) {
            $this->upload_storage = $previous;
            throw $e;
        }

        $this->settings->upload_s3_storage_id = $storage->id;

        return app(UploadStorageService::class)->prepareBucket($storage);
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

    /**
     * Save the instance settings and record the changed field names (never their values).
     */
    private function saveAndAudit(): void
    {
        $changedFields = auditChangedFields($this->settings);
        $this->settings->save();

        if ($changedFields === []) {
            return;
        }

        auditLog('ui.instance.settings.updated', [
            'team_id' => null,
            'resource' => 'instance',
            'section' => 'advanced',
            'changed_fields' => $changedFields,
        ]);
    }

    private function normalizeDomainConnectPrivateKey(string $key): string
    {
        $key = str_replace(["\r\n", "\r"], "\n", trim($key));
        if (! str_contains($key, "\n") && str_contains($key, '\\n')) {
            $key = str_replace('\\n', "\n", $key);
        }

        return $key;
    }

    /**
     * @return array<int, string>|false
     */
    private function normalizeWebhookAllowedInternalHosts(): array|false
    {
        $entries = collect(preg_split('/[,\r\n]+/', $this->webhook_allowed_internal_hosts ?? '') ?: [])
            ->map(fn (string $entry): string => rtrim(strtolower(trim($entry)), '.'))
            ->filter()
            ->unique()
            ->values();

        $invalidEntries = $entries->reject(fn (string $entry): bool => $this->isValidWebhookAllowlistEntry($entry));
        if ($invalidEntries->isNotEmpty()) {
            $this->dispatch('error', 'Invalid webhook internal allowlist entries: '.$invalidEntries->implode(', '));

            return false;
        }

        $this->webhook_allowed_internal_hosts = $entries->implode(',');

        return $entries->all();
    }

    /**
     * Trusted proxies are IPs, CIDR ranges with a prefix (never all addresses), or host names
     * such as a container name.
     */
    private function normalizeTrustedProxies(): bool
    {
        $entries = collect(preg_split('/[,\r\n]+/', $this->trusted_proxies ?? '') ?: [])
            ->map(fn (string $entry): string => rtrim(strtolower(trim($entry)), '.'))
            ->filter()
            ->unique()
            ->values();

        $invalidEntries = $entries->reject(fn (string $entry): bool => $this->isValidTrustedProxyEntry($entry));
        if ($invalidEntries->isNotEmpty()) {
            $this->dispatch('error', 'Invalid trusted proxies: '.$invalidEntries->implode(', '));

            return false;
        }

        $this->trusted_proxies = $entries->implode(',');

        return true;
    }

    private function isValidTrustedProxyEntry(string $entry): bool
    {
        if (filter_var($entry, FILTER_VALIDATE_IP) !== false) {
            return true;
        }

        if (str_contains($entry, '/')) {
            [$ip, $mask] = array_pad(explode('/', $entry, 2), 2, null);
            $maxMask = filter_var($ip, FILTER_VALIDATE_IP, FILTER_FLAG_IPV6) !== false ? 128 : 32;

            return filter_var($ip, FILTER_VALIDATE_IP) !== false
                && ctype_digit((string) $mask)
                && (int) $mask >= 1
                && (int) $mask <= $maxMask;
        }

        return ! str_contains($entry, ':') && filter_var($entry, FILTER_VALIDATE_DOMAIN, FILTER_FLAG_HOSTNAME) !== false;
    }

    private function isValidWebhookAllowlistEntry(string $entry): bool
    {
        if (filter_var($entry, FILTER_VALIDATE_IP)) {
            return true;
        }

        if (str_contains($entry, '/')) {
            [$ip, $mask] = array_pad(explode('/', $entry, 2), 2, null);
            $isIpv6 = filter_var($ip, FILTER_VALIDATE_IP, FILTER_FLAG_IPV6) !== false;
            $maxMask = $isIpv6 ? 128 : 32;

            return filter_var($ip, FILTER_VALIDATE_IP) !== false
                && ctype_digit((string) $mask)
                && (int) $mask >= 0
                && (int) $mask <= $maxMask;
        }

        return filter_var($entry, FILTER_VALIDATE_DOMAIN, FILTER_FLAG_HOSTNAME) !== false;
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
