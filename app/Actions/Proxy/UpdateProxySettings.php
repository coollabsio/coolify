<?php

namespace App\Actions\Proxy;

use App\Enums\ProxyTypes;
use App\Models\ProxyConfigurationVersion;
use App\Models\Server;
use App\Models\ServerSetting;
use App\Models\User;
use App\Rules\SafeExternalUrl;
use Illuminate\Support\Collection;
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
     * Livewire instantSaveUnknownHostStatus(): the status of "Unknown requests" without a redirect (404 or 503).
     * The caller validates it first.
     */
    public static function saveUnknownHostStatus(Server $server, int $unknownHostStatus): void
    {
        $statusChanged = $server->unknownHostStatus() !== $unknownHostStatus;
        $server->proxy->set('unknown_host_status', $unknownHostStatus);
        $server->save();
        self::auditUpdate($server, $statusChanged ? ['unknown_host_status'] : []);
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
        SaveProxyConfiguration::run($server, $proxySettings, 'ui');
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
        SaveProxyConfiguration::run($server, $proxySettings, 'reset');
        $server->save();
        auditLog('ui.server.proxy.configuration_reset', self::auditContext($server));
    }

    /**
     * Saved versions of the proxy file, without their content. Only editors see them, as with the file itself.
     *
     * @return Collection<int, ProxyConfigurationVersion>
     */
    public static function configurationVersions(Server $server, ?User $user): Collection
    {
        if (! in_array($server->proxyType(), [ProxyTypes::TRAEFIK->value, ProxyTypes::CADDY->value], true)
            || ! $user?->can('update', $server)) {
            return collect();
        }

        return $server->proxyConfigurationVersions()
            ->select(['id', 'uuid', 'server_id', 'hash', 'source', 'user_id', 'applied_at', 'created_at'])
            ->with('user:id,name')
            ->get();
    }

    public static function findConfigurationVersion(Server $server, string $uuid): ProxyConfigurationVersion
    {
        return ProxyConfigurationVersion::query()
            ->where('server_id', $server->id)
            ->where('uuid', $uuid)
            ->firstOrFail();
    }

    /**
     * Livewire restoreConfigurationVersion(): saves a saved version as the proxy file. The proxy uses it after a
     * restart.
     */
    public static function restoreConfigurationVersion(Server $server, ProxyConfigurationVersion $version): void
    {
        SaveProxyConfiguration::run($server, $version->configuration, 'restore');
        auditLog('ui.server.proxy.configuration_restored', self::auditContext($server, [
            'version_uuid' => $version->uuid,
            'version_hash' => $version->hash,
        ]));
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
