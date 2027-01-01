<?php

namespace App\Models;

use App\Traits\HasSmtpServers;
use Illuminate\Database\Eloquent\Casts\Attribute;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Once;
use Illuminate\Support\Str;
use Spatie\Url\Url;

class InstanceSettings extends Model
{
    use HasSmtpServers;

    protected $attributes = [
        'is_dashboard_force_https_enabled' => true,
    ];

    protected $fillable = [
        'custom_theme',
        'public_ipv4',
        'public_ipv6',
        'fqdn',
        'public_port_min',
        'public_port_max',
        'do_not_track',
        'is_auto_update_enabled',
        'is_backup_before_update_enabled',
        'auto_update_target_version',
        'auto_update_started_at',
        'is_registration_enabled',
        'disable_registration_when_oauth_enabled',
        'next_channel',
        'smtp_enabled',
        'smtp_from_address',
        'smtp_from_name',
        'notification_from_address',
        'notification_from_name',
        'smtp_recipients',
        'smtp_host',
        'smtp_port',
        'smtp_encryption',
        'smtp_username',
        'smtp_password',
        'smtp_timeout',
        'smtp_ehlo_domain',
        'resend_enabled',
        'resend_api_key',
        'resend_from_address',
        'resend_from_name',
        'is_dns_validation_enabled',
        'custom_dns_servers',
        'domain_connect_private_key',
        'instance_name',
        'is_api_enabled',
        'allowed_ips',
        'trusted_proxies',
        'auto_update_frequency',
        'update_check_frequency',
        'update_channel',
        'update_custom_tag',
        'previous_update_channel',
        'new_version_available',
        'instance_timezone',
        'helper_version',
        'disable_two_step_confirmation',
        'is_sponsorship_popup_enabled',
        'dev_helper_version',
        'is_wire_navigate_enabled',
        'is_mcp_server_enabled',
        'is_terminal_api_enabled',
        'webhook_allowed_internal_hosts',
        'webhook_allow_localhost',
        'avatar_storage_type',
        'avatar_s3_storage_id',
        'image_cdn_url',
        'file_download_s3_storage_id',
        'upload_s3_storage_id',
        'is_dashboard_force_https_enabled',
        'instance_uuid',
        'is_passkey_enabled',
        'is_nodes_enabled',
        'flux_host',
        'flux_port',
    ];

    protected $hidden = [
        'smtp_from_address',
        'smtp_from_name',
        'notification_from_address',
        'notification_from_name',
        'smtp_recipients',
        'smtp_host',
        'smtp_username',
        'smtp_password',
        'resend_api_key',
        'resend_from_address',
        'resend_from_name',
        'domain_connect_private_key',
        'sentinel_token',
        'flux_signing_private_key',
        'flux_internal_token',
    ];

    protected $casts = [
        'disable_two_step_confirmation' => 'boolean',
        'do_not_track' => 'boolean',
        'is_api_enabled' => 'boolean',
        'is_dns_validation_enabled' => 'boolean',
        'is_sponsorship_popup_enabled' => 'boolean',
        'new_version_available' => 'boolean',
        'next_channel' => 'boolean',
        'smtp_enabled' => 'boolean',
        'smtp_from_address' => 'encrypted',
        'smtp_from_name' => 'encrypted',
        'notification_from_address' => 'encrypted',
        'notification_from_name' => 'encrypted',
        'smtp_recipients' => 'encrypted',
        'smtp_host' => 'encrypted',
        'smtp_port' => 'integer',
        'smtp_username' => 'encrypted',
        'smtp_password' => 'encrypted',
        'smtp_timeout' => 'integer',

        'resend_enabled' => 'boolean',
        'resend_api_key' => 'encrypted',
        'resend_from_address' => 'encrypted',
        'resend_from_name' => 'encrypted',
        'domain_connect_private_key' => 'encrypted',

        'allowed_ip_ranges' => 'array',
        'is_auto_update_enabled' => 'boolean',
        'is_backup_before_update_enabled' => 'boolean',
        'auto_update_started_at' => 'datetime',
        'is_registration_enabled' => 'boolean',
        'disable_registration_when_oauth_enabled' => 'boolean',
        'auto_update_frequency' => 'string',
        'update_check_frequency' => 'string',
        'sentinel_token' => 'encrypted',
        'is_wire_navigate_enabled' => 'boolean',
        'is_mcp_server_enabled' => 'boolean',
        'is_terminal_api_enabled' => 'boolean',
        'webhook_allowed_internal_hosts' => 'array',
        'webhook_allow_localhost' => 'boolean',
        'is_dashboard_force_https_enabled' => 'boolean',
        'is_passkey_enabled' => 'boolean',
        'is_nodes_enabled' => 'boolean',
        'flux_port' => 'integer',
        'flux_signing_private_key' => 'encrypted',
        'flux_internal_token' => 'encrypted',
        'server_validation_rate_limit_seconds' => 'integer',
        'server_validation_max_failures_per_ip' => 'integer',
        'server_validation_max_failures_per_team' => 'integer',
    ];

    protected static function booted(): void
    {
        static::creating(function ($settings) {
            if (blank($settings->getAttributes()['auto_update_frequency'] ?? null)) {
                $settings->auto_update_frequency = self::randomAutoUpdateFrequency();
            }
        });

        static::created(function () {
            Once::flush();
        });

        static::updated(function ($settings) {
            // Clear once() cache so subsequent calls get fresh data
            Once::flush();

            if ($settings->wasChanged(['fqdn', 'public_ipv4', 'public_ipv6'])) {
                ServerSetting::followInstanceUrlChange(
                    ServerSetting::instanceSentinelUrl($settings->getOriginal('fqdn'), $settings->getOriginal('public_ipv4'), $settings->getOriginal('public_ipv6')),
                    ServerSetting::instanceSentinelUrl($settings->fqdn, $settings->public_ipv4, $settings->public_ipv6),
                );
            }
        });
    }

    /**
     * Daily auto update at a random minute after midnight, so instances do not all pull images from the registry in the same second.
     */
    public static function randomAutoUpdateFrequency(): string
    {
        return random_int(0, 59).' 0 * * *';
    }

    /**
     * After a switch to a more stable channel, the instance keeps the updates of the channel it left until the stable release of its version is out.
     */
    public function switchUpdateChannel(string $channel): void
    {
        $from = $this->getOriginal('update_channel');
        $this->update_channel = $channel;
        if ($channel === $from) {
            return;
        }

        $channels = ['stable', 'preview', 'nightly'];
        $fromRank = array_search($from, $channels, true);
        $toRank = array_search($channel, $channels, true);
        $followed = $this->getOriginal('previous_update_channel');
        $this->previous_update_channel = match (true) {
            $fromRank === false || $toRank === false || $toRank >= $fromRank => null,
            array_search($followed, $channels, true) > $fromRank => $followed,
            default => $from,
        };
    }

    public function isPasswordRegistrationAllowed(): bool
    {
        if (! $this->is_registration_enabled) {
            return false;
        }

        if (! $this->disable_registration_when_oauth_enabled) {
            return true;
        }

        return ! OauthSetting::where('enabled', true)->exists();
    }

    public function fqdn(): Attribute
    {
        return Attribute::make(
            set: function ($value) {
                if ($value) {
                    $url = Url::fromString($value);
                    $host = $url->getHost();

                    return $url->getScheme().'://'.$host;
                }
            }
        );
    }

    public function updateCheckFrequency(): Attribute
    {
        return Attribute::make(
            set: function ($value) {
                return translate_cron_expression($value);
            },
            get: function ($value) {
                return translate_cron_expression($value);
            }
        );
    }

    public function autoUpdateFrequency(): Attribute
    {
        return Attribute::make(
            set: function ($value) {
                return translate_cron_expression($value);
            },
            get: function ($value) {
                return translate_cron_expression($value);
            }
        );
    }

    public static function get()
    {
        return once(fn () => InstanceSettings::findOrFail(0));
    }

    /** @var array<string, string> The config key in constants.flux and the column of each generated Flux secret. */
    private const FLUX_SECRET_COLUMNS = [
        'signing_key_id' => 'flux_signing_key_id',
        'signing_public_key' => 'flux_signing_public_key',
        'signing_private_key' => 'flux_signing_private_key',
        'internal_token' => 'flux_internal_token',
    ];

    /**
     * Fills the constants.flux secrets that no FLUX_* environment variable sets (development and Coolify Cloud set them)
     * with the generated values. Before the migrations run, the settings row or its columns do not exist yet.
     */
    public static function useStoredFluxSecrets(): void
    {
        $missing = array_filter(self::FLUX_SECRET_COLUMNS, fn (string $key): bool => blank(config("constants.flux.{$key}")), ARRAY_FILTER_USE_KEY);
        if ($missing === []) {
            return;
        }
        $stored = rescue(function () use ($missing): array {
            $settings = self::query()->whereKey(0)->first(['id', ...array_values($missing)]);

            return array_filter(array_map(fn (string $column) => $settings?->{$column}, $missing), filled(...));
        }, [], report: false);
        foreach ($stored as $key => $value) {
            config(["constants.flux.{$key}" => $value]);
        }
    }

    /**
     * Generates the Flux signing key pair, key ID, and internal token once, on the first start.
     */
    public static function ensureFluxSecrets(): void
    {
        (new self)->getConnection()->transaction(function (): void {
            $settings = self::query()->lockForUpdate()->findOrFail(0);
            if (filled($settings->flux_signing_key_id) && filled($settings->flux_internal_token)) {
                return;
            }
            $keyPair = sodium_crypto_sign_keypair();
            $settings->forceFill([
                'flux_signing_key_id' => 'coolify-'.bin2hex(random_bytes(8)),
                'flux_signing_public_key' => base64_encode(sodium_crypto_sign_publickey($keyPair)),
                'flux_signing_private_key' => base64_encode(sodium_crypto_sign_secretkey($keyPair)),
                'flux_internal_token' => bin2hex(random_bytes(32)),
            ])->save();
        });
        self::useStoredFluxSecrets();
    }

    public function ensureInstanceUuid(): string
    {
        if (blank($this->instance_uuid)) {
            $this->forceFill(['instance_uuid' => (string) Str::uuid()])->saveQuietly();
        }

        return $this->instance_uuid;
    }

    // public function getRecipients($notification)
    // {
    //     $recipients = data_get($notification, 'emails', null);
    //     if (is_null($recipients) || $recipients === '') {
    //         return [];
    //     }

    //     return explode(',', $recipients);
    // }

    public function getTitleDisplayName(): string
    {
        $instanceName = $this->instance_name;
        if (! $instanceName) {
            return '';
        }

        return "[{$instanceName}]";
    }

    // public function helperVersion(): Attribute
    // {
    //     return Attribute::make(
    //         get: function ($value) {
    //             if (isDev()) {
    //                 return 'latest';
    //             }

    //             return $value;
    //         }
    //     );
    // }
}
