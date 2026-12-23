<?php

namespace App\Actions\Settings;

use App\Models\OauthSetting;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The fields, rules, and save steps of one OAuth provider on the Authentication settings page. The Livewire page
 * (Livewire\SettingsOauth) and its Svelte version (Web\Settings\OauthController) use them. The caller
 * authorizes the user (InstanceSettingsPolicy::update) and validates the fields with rules().
 */
class SaveOauthSetting
{
    use AsAction;

    /**
     * Fill, check, save, and audit one provider. A provider that is turned on but cannot be is turned off,
     * and the exception message is the error toast text.
     *
     * @param  array<string, mixed>  $data  the fields of oauthSettingToArray()
     */
    public function handle(OauthSetting $oauth, array $data): OauthSetting
    {
        self::fill($oauth, $data);

        if ($oauth->enabled) {
            if (! $oauth->couldBeEnabled()) {
                $oauth->update(['enabled' => false]);
                throw new \Exception('OAuth settings are not complete for '.$oauth->provider.'.<br/>Please fill in all required fields.');
            }

            if ($oauth->isOidc() && ! in_array('openid', $oauth->scopeList(), true)) {
                $oauth->update(['enabled' => false]);
                throw new \Exception("OIDC scopes must include 'openid'.");
            }
        }

        $oauth->save();
        self::audit($oauth, 'updated');

        return $oauth;
    }

    /**
     * @return array<string, mixed>
     */
    public static function rules(string $provider, string $prefix = ''): array
    {
        return [
            "{$prefix}enabled" => 'required|boolean',
            "{$prefix}client_id" => 'nullable|string',
            "{$prefix}client_secret" => 'nullable|string',
            "{$prefix}redirect_uri" => ['nullable', 'string', 'max:2048', 'url:http,https', self::callbackPathRule($provider)],
            "{$prefix}tenant" => 'nullable|string',
            "{$prefix}base_url" => 'nullable|string|max:2048|url:http,https',
            "{$prefix}custom_label" => 'nullable|string|max:255',
            "{$prefix}scopes" => 'nullable|string|max:1000',
            "{$prefix}allow_registration" => 'boolean',
            "{$prefix}auto_join_root_team" => 'boolean',
            "{$prefix}require_email_verified" => 'boolean',
            "{$prefix}use_pkce" => 'boolean',
            "{$prefix}clock_skew_seconds" => 'nullable|integer|min:0|max:600',
        ];
    }

    /**
     * The provider sends the browser back to the redirect URI. Only the callback route can
     * finish the login; any other path falls through to the catch-all route, which sends
     * the user to the login page without an error.
     */
    private static function callbackPathRule(string $provider): \Closure
    {
        return function (string $attribute, mixed $value, \Closure $fail) use ($provider): void {
            $expectedPath = route('auth.callback', $provider, false);
            $path = rtrim((string) parse_url((string) $value, PHP_URL_PATH), '/');

            if ($path !== $expectedPath) {
                $fail("The redirect URI must end with {$expectedPath}.");
            }
        };
    }

    /**
     * @param  array<string, mixed>  $data
     */
    public static function fill(OauthSetting $oauth, array $data): void
    {
        $oauth->fill([
            'enabled' => (bool) ($data['enabled'] ?? false),
            'client_id' => $data['client_id'] ?? null,
            'client_secret' => $data['client_secret'] ?? null,
            'redirect_uri' => self::nullableString($data['redirect_uri'] ?? null),
            'tenant' => $data['tenant'] ?? null,
            'base_url' => self::nullableString($data['base_url'] ?? null),
            'custom_label' => $data['custom_label'] ?? null,
            'scopes' => $data['scopes'] ?? null,
            'allow_registration' => (bool) ($data['allow_registration'] ?? false),
            'auto_join_root_team' => (bool) ($data['auto_join_root_team'] ?? false),
            'require_email_verified' => (bool) ($data['require_email_verified'] ?? true),
            'use_pkce' => (bool) ($data['use_pkce'] ?? true),
            'clock_skew_seconds' => (int) ($data['clock_skew_seconds'] ?? 60),
        ]);
    }

    private static function nullableString(mixed $value): ?string
    {
        if ($value === null) {
            return null;
        }

        $value = trim((string) $value);

        return $value === '' ? null : $value;
    }

    /**
     * @return array<string, mixed>
     */
    public static function toArray(OauthSetting $setting): array
    {
        return [
            'id' => $setting->id,
            'provider' => $setting->provider,
            'enabled' => $setting->enabled,
            'client_id' => $setting->client_id,
            'client_secret' => $setting->client_secret,
            'redirect_uri' => $setting->redirect_uri,
            'tenant' => $setting->tenant,
            'base_url' => $setting->base_url,
            'custom_label' => $setting->custom_label,
            'scopes' => $setting->scopes ?: 'openid email profile',
            'allow_registration' => $setting->allow_registration,
            'auto_join_root_team' => $setting->auto_join_root_team,
            'require_email_verified' => $setting->require_email_verified ?? true,
            'use_pkce' => $setting->use_pkce ?? true,
            'clock_skew_seconds' => $setting->clock_skew_seconds ?? 60,
            'label' => self::label($setting->provider),
        ];
    }

    public static function label(string $provider): string
    {
        return match ($provider) {
            'oidc' => 'OpenID Connect',
            'gitlab' => 'GitLab',
            default => str($provider)->headline()->toString(),
        };
    }

    public static function audit(OauthSetting $oauth, string $action): void
    {
        auditLog("ui.oauth_setting.{$action}", [
            'team_id' => null,
            'resource' => 'oauth_setting',
            'oauth_setting_name' => $oauth->provider,
            'provider' => $oauth->provider,
            'enabled' => $oauth->enabled,
            'changed_fields' => array_values(array_diff(array_keys($oauth->getChanges()), ['client_secret', 'updated_at'])),
        ]);
    }
}
