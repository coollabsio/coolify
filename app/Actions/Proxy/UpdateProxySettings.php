<?php

namespace App\Actions\Proxy;

use App\Models\Server;
use App\Models\ServerSetting;
use App\Rules\SafeExternalUrl;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The saves of the proxy configuration page. The Livewire page (Livewire\Server\Proxy) and its Svelte version
 * (Web\Server\ServerProxyController) use this action. The caller authorizes `update` on the server and validates
 * the fields with rules().
 */
class UpdateProxySettings
{
    use AsAction;

    /**
     * Field name => validation rules. The field names are the properties of the Livewire page.
     *
     * @return array<string, mixed>
     */
    public static function rules(): array
    {
        return [
            'generateExactLabels' => 'required|boolean',
            'redirectUrl' => ['nullable', new SafeExternalUrl],
            'certificateResolver' => ['nullable', 'string', 'max:255', 'regex:'.ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_PATTERN],
            'customErrorPage' => ['nullable', 'string', proxyPageSizeRule('custom error page')],
        ];
    }

    /**
     * Livewire instantSave(): the generated labels and the certificate resolver.
     */
    public function handle(Server $server, bool $generateExactLabels, ?string $certificateResolver): void
    {
        $server->settings->generate_exact_labels = $generateExactLabels;
        $server->settings->traefik_certificate_resolver = $certificateResolver ?: null;
        $changedFields = auditChangedFields($server->settings);
        $server->settings->save();
        self::auditUpdate($server, $changedFields);

        // Coolify's own dashboard and catch-all routes use the resolver too.
        if (in_array('traefik_certificate_resolver', $changedFields, true)) {
            $server->setupDynamicProxyConfiguration();
            $server->setupDefaultRedirect();
        }
    }

    /**
     * Livewire instantSaveRedirect(): "Unknown requests".
     */
    public static function saveRedirectEnabled(Server $server, bool $redirectEnabled): void
    {
        $redirectChanged = (bool) data_get($server->proxy, 'redirect_enabled', true) !== $redirectEnabled;
        $server->proxy->redirect_enabled = $redirectEnabled;
        $server->save();
        self::auditUpdate($server, $redirectChanged ? ['redirect_enabled'] : []);
        $server->setupDefaultRedirect();
    }

    /**
     * Livewire resetCustomErrorPage().
     */
    public static function resetCustomErrorPage(Server $server): void
    {
        $server->proxy_error_page = null;
        $server->save();
        $server->setupDefaultRedirect();
    }

    /**
     * Livewire submit(): the proxy compose file, the redirect URL, the custom error page, and the settings.
     */
    public static function saveConfiguration(Server $server, mixed $proxySettings, ?string $redirectUrl, ?string $customErrorPage, bool $generateExactLabels, ?string $certificateResolver): void
    {
        SaveProxyConfiguration::run($server, $proxySettings);
        $server->proxy->redirect_url = $redirectUrl;
        $server->proxy_error_page = filled($customErrorPage) ? $customErrorPage : null;
        $server->save();
        self::make()->handle($server, $generateExactLabels, $certificateResolver);
        auditLog('ui.server.proxy.configuration_saved', self::auditContext($server));
        $server->setupDefaultRedirect();
    }

    /**
     * Livewire resetProxyConfiguration(): saves the regenerated default compose file
     * (GetProxyConfiguration::run($server, forceRegenerate: true)).
     */
    public static function saveDefaultConfiguration(Server $server, string $proxySettings): void
    {
        SaveProxyConfiguration::run($server, $proxySettings);
        $server->save();
        auditLog('ui.server.proxy.configuration_reset', self::auditContext($server));
    }

    /**
     * @param  array<int, string>  $changedFields
     */
    private static function auditUpdate(Server $server, array $changedFields): void
    {
        if ($changedFields === []) {
            return;
        }

        auditLog('ui.server.proxy.updated', self::auditContext($server, [
            'changed_fields' => $changedFields,
        ]));
    }

    /**
     * @param  array<string, mixed>  $context
     * @return array<string, mixed>
     */
    private static function auditContext(Server $server, array $context = []): array
    {
        return array_merge([
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
        ], $context);
    }
}
