<?php

namespace App\Actions\Settings;

use App\Models\InstanceSettings;
use App\Models\S3Storage;
use App\Rules\ValidDnsServers;
use App\Rules\ValidIpOrCidr;
use App\Services\FileDownloadStorageService;
use App\Services\UploadStorageService;
use Illuminate\Support\Facades\Validator;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Validates, normalizes, and saves the instance settings of the Advanced settings page. The Livewire page
 * (Livewire\Settings\Advanced) and its Svelte version (Web\Settings\AdvancedController) use these steps in the
 * same order. The caller authorizes the user (InstanceSettingsPolicy::update).
 *
 * A step that rejects a value throws an exception whose message is the error toast text.
 */
class UpdateAdvancedSettings
{
    use AsAction;

    /**
     * The form fields that both pages send. Booleans and integers are typed properties of the Livewire component.
     * fill() keeps the saved `is_terminal_api_enabled`, `trusted_proxies`, and `is_wire_navigate_enabled` when the
     * caller does not send them. The Svelte page has no Navigation setting, so it never sends the last one.
     */
    public const BOOLEAN_FIELDS = [
        'is_registration_enabled',
        'disable_registration_when_oauth_enabled',
        'do_not_track',
        'is_dns_validation_enabled',
        'is_api_enabled',
        'is_sponsorship_popup_enabled',
        'disable_two_step_confirmation',
        'is_passkey_enabled',
        'is_wire_navigate_enabled',
        'is_mcp_server_enabled',
        'webhook_allow_localhost',
    ];

    /**
     * @return array<string, mixed>
     */
    public static function rules(): array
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

    /**
     * The `allowed_ips` check that runs before each save, also on an instant save.
     */
    public static function allowedIpsError(?string $allowedIps): ?string
    {
        $validator = Validator::make(
            ['allowed_ips' => $allowedIps],
            ['allowed_ips' => self::rules()['allowed_ips']],
        );

        return $validator->fails() ? $validator->errors()->first('allowed_ips') : null;
    }

    public static function normalizeCustomDnsServers(?string $servers): string
    {
        $servers = str($servers)->replaceEnd(',', '')->trim();

        return str($servers)->trim()->explode(',')->map(function ($dns) {
            return str($dns)->trim()->lower();
        })->unique()->implode(',');
    }

    public static function trimAllowedIps(?string $allowedIps): string
    {
        return str($allowedIps)->replaceEnd(',', '')->trim()->toString();
    }

    /**
     * Checks each IP and subnet of a trimmed allow list and removes duplicates. An empty list and a list with
     * 0.0.0.0 (allow all) stay as they are.
     *
     * @throws \InvalidArgumentException
     */
    public static function normalizeAllowedIps(string $allowedIps): string
    {
        if (empty($allowedIps) || in_array('0.0.0.0', array_map('trim', explode(',', $allowedIps)))) {
            return $allowedIps;
        }

        $invalidEntries = [];
        $validEntries = str($allowedIps)->trim()->explode(',')->map(function ($entry) use (&$invalidEntries) {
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
            throw new \InvalidArgumentException('Invalid IP addresses or subnets: '.implode(', ', $invalidEntries));
        }

        if (empty($validEntries)) {
            throw new \InvalidArgumentException('No valid IP addresses or subnets provided');
        }

        return implode(',', deduplicateAllowlist($validEntries));
    }

    /**
     * @return array<int, string>
     *
     * @throws \InvalidArgumentException
     */
    public static function normalizeWebhookAllowedInternalHosts(?string $hosts): array
    {
        $entries = collect(preg_split('/[,\r\n]+/', $hosts ?? '') ?: [])
            ->map(fn (string $entry): string => rtrim(strtolower(trim($entry)), '.'))
            ->filter()
            ->unique()
            ->values();

        $invalidEntries = $entries->reject(fn (string $entry): bool => self::isValidWebhookAllowlistEntry($entry));
        if ($invalidEntries->isNotEmpty()) {
            throw new \InvalidArgumentException('Invalid webhook internal allowlist entries: '.$invalidEntries->implode(', '));
        }

        return $entries->all();
    }

    /**
     * Trusted proxies are IPs, CIDR ranges with a prefix (never all addresses), or host names such as a container
     * name. Returns the normalized comma-separated list.
     *
     * @throws \InvalidArgumentException
     */
    public static function normalizeTrustedProxies(?string $trustedProxies): string
    {
        $entries = collect(preg_split('/[,\r\n]+/', $trustedProxies ?? '') ?: [])
            ->map(fn (string $entry): string => rtrim(strtolower(trim($entry)), '.'))
            ->filter()
            ->unique()
            ->values();

        $invalidEntries = $entries->reject(fn (string $entry): bool => self::isValidTrustedProxyEntry($entry));
        if ($invalidEntries->isNotEmpty()) {
            throw new \InvalidArgumentException('Invalid trusted proxies: '.$invalidEntries->implode(', '));
        }

        return $entries->implode(',');
    }

    public static function normalizeDomainConnectPrivateKey(string $key): string
    {
        $key = str_replace(["\r\n", "\r"], "\n", trim($key));
        if (! str_contains($key, "\n") && str_contains($key, '\\n')) {
            $key = str_replace('\\n', "\n", $key);
        }

        return $key;
    }

    /**
     * Copies the fields of an instant save to the settings (without saving them). The webhook allow list is only
     * changed when the caller passes the normalized list of a Save.
     *
     * @param  array<string, mixed>  $values
     * @param  array<int, string>|null  $webhookAllowedInternalHosts
     */
    public static function fill(InstanceSettings $settings, array $values, ?array $webhookAllowedInternalHosts = null): void
    {
        $settings->is_registration_enabled = $values['is_registration_enabled'];
        $settings->disable_registration_when_oauth_enabled = $values['disable_registration_when_oauth_enabled'];
        $settings->do_not_track = $values['do_not_track'];
        $settings->is_dns_validation_enabled = $values['is_dns_validation_enabled'];
        $settings->custom_dns_servers = $values['custom_dns_servers'];
        $settings->is_api_enabled = $values['is_api_enabled'];
        $settings->allowed_ips = $values['allowed_ips'];
        if (array_key_exists('trusted_proxies', $values)) {
            $settings->trusted_proxies = filled($values['trusted_proxies']) ? $values['trusted_proxies'] : null;
        }
        $settings->is_sponsorship_popup_enabled = $values['is_sponsorship_popup_enabled'];
        $settings->disable_two_step_confirmation = $values['disable_two_step_confirmation'];
        $settings->is_passkey_enabled = $values['is_passkey_enabled'];
        if (array_key_exists('is_wire_navigate_enabled', $values)) {
            $settings->is_wire_navigate_enabled = $values['is_wire_navigate_enabled'];
        }
        $settings->is_mcp_server_enabled = $values['is_mcp_server_enabled'];
        if (array_key_exists('is_terminal_api_enabled', $values)) {
            $settings->is_terminal_api_enabled = $values['is_terminal_api_enabled'];
        }
        $settings->webhook_allowed_internal_hosts = $webhookAllowedInternalHosts ?? $settings->webhook_allowed_internal_hosts ?? [];
        $settings->webhook_allow_localhost = $values['webhook_allow_localhost'];
        $settings->image_cdn_url = filled($values['image_cdn_url']) ? rtrim($values['image_cdn_url'], '/') : null;
    }

    /**
     * @throws \InvalidArgumentException when the storage is not a usable S3 storage of the root team
     */
    public static function applyAvatarStorage(InstanceSettings $settings, string $avatarStorage): void
    {
        if ($avatarStorage === 'local') {
            $settings->avatar_storage_type = 'local';
            $settings->avatar_s3_storage_id = null;

            return;
        }

        $storageId = (int) str($avatarStorage)->after('s3:')->value();
        $storage = self::usableRootS3Storage($storageId);

        if (! $storage || $avatarStorage !== 's3:'.$storage->id) {
            throw new \InvalidArgumentException('The selected avatar storage is not available.');
        }

        $settings->avatar_storage_type = 's3';
        $settings->avatar_s3_storage_id = $storage->id;
    }

    /**
     * Selecting a storage adds the auto-delete lifecycle rule to its bucket. The setting is refused when the bucket
     * is listable by anonymous users or does not accept the rule.
     *
     * @throws \InvalidArgumentException when the storage is not a usable S3 storage of the root team
     * @throws \RuntimeException when the bucket is public or refuses the lifecycle rule
     */
    public static function applyFileDownloadStorage(InstanceSettings $settings, string $fileDownloadStorage): void
    {
        if ($fileDownloadStorage === 'stream') {
            $settings->file_download_s3_storage_id = null;

            return;
        }

        $storageId = (int) str($fileDownloadStorage)->after('s3:')->value();
        if ($storageId === $settings->file_download_s3_storage_id) {
            return;
        }

        $storage = self::usableRootS3Storage($storageId);

        if (! $storage || $fileDownloadStorage !== 's3:'.$storage->id) {
            throw new \InvalidArgumentException('The selected file download storage is not available.');
        }

        $downloads = app(FileDownloadStorageService::class);
        $downloads->ensureBucketIsPrivate($storage);
        $downloads->ensureLifecycleRule($storage);

        $settings->file_download_s3_storage_id = $storage->id;
    }

    /**
     * Selecting a storage adds the CORS rule for browser uploads and an auto-delete lifecycle rule to its bucket.
     * The setting is refused when the bucket is listable by anonymous users, because it holds uploaded files such
     * as database backups.
     *
     * @return list<string> Bucket rules that Coolify could not add; the admin must add them.
     *
     * @throws \InvalidArgumentException when the storage is not a usable S3 storage of the root team
     * @throws \RuntimeException when the bucket is public
     */
    public static function applyUploadStorage(InstanceSettings $settings, string $uploadStorage): array
    {
        if ($uploadStorage === 'local') {
            $settings->upload_s3_storage_id = null;

            return [];
        }

        $storageId = (int) str($uploadStorage)->after('s3:')->value();
        if ($storageId === $settings->upload_s3_storage_id) {
            return [];
        }

        $storage = self::usableRootS3Storage($storageId);

        if (! $storage || $uploadStorage !== 's3:'.$storage->id) {
            throw new \InvalidArgumentException('The selected upload storage is not available.');
        }

        app(FileDownloadStorageService::class)->ensureBucketIsPrivate($storage);

        $settings->upload_s3_storage_id = $storage->id;

        return app(UploadStorageService::class)->prepareBucket($storage);
    }

    public static function uploadStorageValue(InstanceSettings $settings): string
    {
        return $settings->upload_s3_storage_id
            ? 's3:'.$settings->upload_s3_storage_id
            : 'local';
    }

    /**
     * Saves the instance settings and records the changed field names (never their values).
     */
    public static function saveAndAudit(InstanceSettings $settings): void
    {
        $changedFields = auditChangedFields($settings);
        $settings->save();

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

    /**
     * The storages that can hold avatars and file downloads, as listbox options.
     *
     * @return array<int, array{value: string, label: string}>
     */
    public static function storageOptions(): array
    {
        return [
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
    }

    public static function avatarStorageValue(InstanceSettings $settings): string
    {
        return $settings->avatar_storage_type === 's3' && $settings->avatar_s3_storage_id
            ? 's3:'.$settings->avatar_s3_storage_id
            : 'local';
    }

    public static function fileDownloadStorageValue(InstanceSettings $settings): string
    {
        return $settings->file_download_s3_storage_id
            ? 's3:'.$settings->file_download_s3_storage_id
            : 'stream';
    }

    private static function usableRootS3Storage(int $storageId): ?S3Storage
    {
        return S3Storage::query()
            ->s3Only()
            ->whereTeamId(0)
            ->where('is_usable', true)
            ->find($storageId);
    }

    private static function isValidTrustedProxyEntry(string $entry): bool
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

    private static function isValidWebhookAllowlistEntry(string $entry): bool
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
}
