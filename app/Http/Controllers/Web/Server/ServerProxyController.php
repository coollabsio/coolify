<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Proxy\GetProxyConfiguration;
use App\Actions\Proxy\GetProxyVersionWarnings;
use App\Actions\Proxy\UpdateProxySettings;
use App\Enums\ProxyTypes;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithToasts;
use App\Models\ProxyConfigurationVersion;
use App\Models\Server;
use App\Support\ServerLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the proxy configuration page of a server (Livewire\Server\Proxy\Show with
 * Livewire\Server\Proxy). Each action answers JSON with the toasts of the Livewire method; the page then reloads
 * its props. The proxy start, stop, and restart buttons are in components/server/ServerLayout.svelte.
 */
class ServerProxyController extends Controller
{
    use AnswersWithToasts;

    public function show(Request $request, string $server_uuid): Response
    {
        // Livewire Show::mount(): firstOrFail() through handleError() answers 404.
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        // Livewire Proxy::mount(). Nothing is loaded yet, so this clears nothing; it stays for parity.
        GetProxyVersionWarnings::clearAppliedTraefikBranchWarning($server, null);

        $proxyType = $server->proxyType();

        return Inertia::render('Server/Proxy/Show', [
            'title' => 'Proxy Configuration | Coolify',
            ...ServerLayout::props($server, $request),
            'isFunctional' => $server->isFunctional(),
            'canUpdate' => Gate::allows('update', $server),
            'proxy' => [
                'type' => $proxyType,
                'status' => (string) ($server->proxy->status ?? ''),
                'statusLabel' => str($server->proxy->status)->headline()->value(),
                'hasDetectedVersion' => filled($server->detected_traefik_version),
                'recommendedCaddyImage' => Server::RECOMMENDED_CADDY_PROXY_IMAGE,
                'isTraefik' => $proxyType === ProxyTypes::TRAEFIK->value,
                'isCaddy' => $proxyType === 'CADDY',
                'isSwarm' => (bool) $server->isSwarm(),
                // livewire/server/proxy.blade.php: the saved settings differ from the applied ones.
                'changed' => $server->proxy->last_applied_settings && $server->proxy->last_saved_settings !== $server->proxy->last_applied_settings,
                'pending' => $server->hasPendingProxyConfiguration(),
                'configurationFilePath' => rtrim($server->proxyPath(), '/').'/docker-compose.yml',
                // Before the configuration file is loaded (Livewire $proxySettings = null).
                'warnings' => $this->warnings($server, null),
                // livewire/server/proxy.blade.php: the "Request P-384 certificates" callout when false.
                'requestsP384' => $server->proxyRequestsP384Certificates(),
                'certificatesUrl' => route('server.proxy.certificates', ['server_uuid' => $server->uuid], absolute: false),
            ],
            // Livewire getConfigurationVersionsProperty(): only editors see the history.
            'history' => $this->history($server, $request),
            'form' => [
                'generateExactLabels' => (bool) ($server->settings->generate_exact_labels ?? false),
                'redirectEnabled' => (bool) data_get($server, 'proxy.redirect_enabled', true),
                'redirectUrl' => data_get($server, 'proxy.redirect_url'),
                'unknownHostStatus' => $server->unknownHostStatus(),
                'certificateResolver' => $server->settings->traefik_certificate_resolver,
                'customErrorPage' => $server->proxy_error_page,
            ],
            'errorPageMaxKb' => Server::PROXY_ERROR_PAGE_MAX_BYTES / 1024,
            'serverName' => $server->name,
            'urls' => [
                'select' => route('server.proxy.select', ['server_uuid' => $server->uuid], absolute: false),
                'switch' => route('server.proxy.switch', ['server_uuid' => $server->uuid], absolute: false),
                'settings' => route('server.proxy.settings', ['server_uuid' => $server->uuid], absolute: false),
                'redirect' => route('server.proxy.redirect', ['server_uuid' => $server->uuid], absolute: false),
                'unknownHostStatus' => route('server.proxy.unknown-host-status', ['server_uuid' => $server->uuid], absolute: false),
                'resetErrorPage' => route('server.proxy.error-page.reset', ['server_uuid' => $server->uuid], absolute: false),
                'save' => route('server.proxy.save', ['server_uuid' => $server->uuid], absolute: false),
                'configuration' => route('server.proxy.configuration', ['server_uuid' => $server->uuid], absolute: false),
                'resetConfiguration' => route('server.proxy.configuration.reset', ['server_uuid' => $server->uuid], absolute: false),
            ],
        ]);
    }

    /**
     * Livewire Proxy::selectProxy(): sets the proxy type and starts it. The page reloads after it (reloadWindow).
     */
    public function select(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('update', $server);
            $server->changeProxy((string) $request->input('proxy_type'), async: false);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->toasts([], ['reload' => true]);
    }

    /**
     * Livewire Proxy::changeProxy() ("Switch proxy"): forgets the proxy, so the page shows the proxy choice again.
     */
    public function switch(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('update', $server);
            $server->proxy = null;
            $server->detected_traefik_version = null;
            $server->traefik_outdated_info = null;
            $server->save();
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->toasts([], ['reload' => true]);
    }

    /**
     * Livewire Proxy::instantSave(): the generated labels and the certificate resolver. Like Livewire, every field
     * of the form is validated.
     */
    public function settings(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('update', $server);
            $form = $this->validated($request);
            UpdateProxySettings::run($server, $form['generateExactLabels'], $form['certificateResolver']);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->toasts([['success', null, 'Settings saved.']]);
    }

    /**
     * Livewire Proxy::instantSaveRedirect() ("Unknown requests").
     */
    public function redirect(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('update', $server);
            $request->validate(['redirectEnabled' => ['required', 'boolean']]);
            UpdateProxySettings::saveRedirectEnabled($server, $request->boolean('redirectEnabled'));
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->toasts([['success', null, 'Proxy configuration saved.']]);
    }

    /**
     * Livewire Proxy::instantSaveUnknownHostStatus() ("Status for unknown hosts").
     */
    public function unknownHostStatus(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        $this->authorize('update', $server);
        try {
            $request->validate(['unknownHostStatus' => ['required', 'integer', 'in:404,503']]);
            UpdateProxySettings::saveUnknownHostStatus($server, $request->integer('unknownHostStatus'));
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->toasts([['success', null, 'Proxy configuration saved.']]);
    }

    /**
     * Livewire Proxy::resetCustomErrorPage().
     */
    public function resetErrorPage(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('update', $server);
            UpdateProxySettings::resetCustomErrorPage($server);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->toasts([['success', null, 'Default error page restored.']]);
    }

    /**
     * Livewire Proxy::submit(): the compose file and every field.
     */
    public function save(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('update', $server);
            $form = $this->validated($request);
            $proxySettings = $request->input('proxySettings');
            UpdateProxySettings::saveConfiguration(
                $server,
                is_string($proxySettings) ? $proxySettings : null,
                $form['redirectUrl'],
                $form['customErrorPage'],
                $form['generateExactLabels'],
                $form['certificateResolver'],
            );
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        // Livewire recomputes the version callouts on each render, with the saved file.
        return $this->toasts([['success', null, 'Proxy configuration saved.']], [
            'warnings' => $this->warnings($server->refresh(), is_string($proxySettings) ? $proxySettings : null),
        ]);
    }

    /**
     * Livewire Proxy::loadProxyConfiguration() (x-init). The file can hold secrets: a user who cannot edit the
     * server gets no content.
     */
    public function configuration(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        if (! $request->user()?->can('update', $server)) {
            return $this->toasts([], ['configuration' => null, 'warnings' => $this->warnings($server, null)]);
        }

        try {
            $configuration = GetProxyConfiguration::run($server);
            GetProxyVersionWarnings::clearAppliedTraefikBranchWarning($server, $configuration);
        } catch (\Throwable $e) {
            return $this->errorToast($e, ['configuration' => null, 'warnings' => $this->warnings($server, null)]);
        }

        return $this->toasts([], ['configuration' => $configuration, 'warnings' => $this->warnings($server->refresh(), $configuration)]);
    }

    /**
     * Livewire Proxy::resetProxyConfiguration() (confirmed with the server name). Answers the new file.
     */
    public function resetConfiguration(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('update', $server);
            $configuration = GetProxyConfiguration::run($server, forceRegenerate: true);
            UpdateProxySettings::saveDefaultConfiguration($server, $configuration);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->toasts([['success', null, 'Proxy configuration reset to default.']], [
            'configuration' => $configuration,
            'warnings' => $this->warnings($server, $configuration),
        ]);
    }

    /**
     * Livewire Proxy::showConfigurationVersionDiff(): a saved version and the current proxy file, for the diff editor.
     */
    public function versionDiff(string $server_uuid, string $version_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        $this->authorize('update', $server);
        $version = UpdateProxySettings::findConfigurationVersion($server, $version_uuid);

        return response()->json([
            'original' => $version->configuration,
            'modified' => (string) $server->proxy->get('last_saved_proxy_configuration'),
            'label' => $version->created_at->format('Y-m-d H:i:s').' · '.substr($version->hash, 0, 8),
        ]);
    }

    /**
     * Livewire Proxy::restoreConfigurationVersion(): saves the version as the proxy file. Answers the new file.
     */
    public function restoreVersion(string $server_uuid, string $version_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        $this->authorize('update', $server);
        $version = UpdateProxySettings::findConfigurationVersion($server, $version_uuid);
        try {
            UpdateProxySettings::restoreConfigurationVersion($server, $version);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->toasts([['success', null, 'Proxy configuration restored. Restart the proxy to apply it.']], [
            'configuration' => $version->configuration,
            'warnings' => $this->warnings($server->refresh(), $version->configuration),
        ]);
    }

    /**
     * livewire/server/proxy-configuration-history.blade.php: the saved versions without their content, newest first.
     *
     * @return array{maxVersions: int, versions: list<array<string, mixed>>, urls: array{diff: string, restore: string}}
     */
    private function history(Server $server, Request $request): array
    {
        $versions = UpdateProxySettings::configurationVersions($server, $request->user());
        $appliedUuid = $versions->firstWhere('hash', $server->proxy->last_applied_settings)?->uuid;
        $sourceLabels = ['ui' => 'Editor', 'api' => 'API', 'reset' => 'Reset', 'restore' => 'Restore', 'system' => 'Coolify'];

        return [
            'maxVersions' => ProxyConfigurationVersion::MAX_VERSIONS,
            'versions' => $versions->values()->map(fn (ProxyConfigurationVersion $version, int $index): array => [
                'uuid' => $version->uuid,
                'savedAt' => $version->created_at->format('Y-m-d H:i'),
                'savedAtIso' => $version->created_at->toIso8601String(),
                'by' => $version->user?->name ?? 'Coolify',
                'source' => $sourceLabels[$version->source] ?? $version->source,
                'hash' => substr($version->hash, 0, 8),
                'isCurrent' => $index === 0,
                'isApplied' => $version->uuid === $appliedUuid,
            ])->all(),
            'urls' => [
                'diff' => route('server.proxy.configuration.versions.diff', ['server_uuid' => $server->uuid, 'version_uuid' => '__uuid__'], absolute: false),
                'restore' => route('server.proxy.configuration.versions.restore', ['server_uuid' => $server->uuid, 'version_uuid' => '__uuid__'], absolute: false),
            ],
        ];
    }

    /**
     * GetProxyVersionWarnings with the post quantum notes of livewire/server/proxy.blade.php: the Traefik version
     * that adds X25519MLKEM768 in the patch or the minor update callout, and the Caddy image without it.
     *
     * @return array<string, mixed>
     */
    private function warnings(Server $server, ?string $proxySettings): array
    {
        $warnings = GetProxyVersionWarnings::run($server, $proxySettings);
        $needsPostQuantumTls = Server::traefikSupportsPostQuantumTls($warnings['traefikVersionForWarning']) === false;
        $patchAddsPostQuantumTls = $needsPostQuantumTls && $warnings['isTraefikOutdated']
            && Server::traefikSupportsPostQuantumTls($warnings['latestTraefikVersion']) === true;
        $minorAddsPostQuantumTls = $needsPostQuantumTls && ! $patchAddsPostQuantumTls
            && Server::traefikSupportsPostQuantumTls($warnings['latestNewerTraefikVersion']) === true;
        $caddyImage = $server->proxySupportsPostQuantumTls() === false ? $server->configuredCaddyProxyImage() : null;

        return [
            ...$warnings,
            'patchPostQuantumVersion' => $patchAddsPostQuantumTls ? $warnings['latestTraefikVersion'] : null,
            'minorPostQuantumVersion' => $minorAddsPostQuantumTls ? $warnings['latestNewerTraefikVersion'] : null,
            'caddyPostQuantumImage' => $caddyImage,
            // components/server/caddy-image-outdated-callout.blade.php: the analytics sentence below version 2.9.
            'caddyImageBelowCurrent' => $caddyImage !== null && Server::caddyDockerProxyImageVersion($caddyImage) < Server::MINIMUM_CURRENT_CADDY_PROXY_VERSION,
        ];
    }

    private function server(string $uuid): Server
    {
        return Server::ownedByCurrentTeam()->whereUuid($uuid)->firstOrFail();
    }

    /**
     * The fields of UpdateProxySettings::rules(), as the Livewire properties hold them.
     *
     * @return array{generateExactLabels: bool, redirectUrl: string|null, certificateResolver: string|null, customErrorPage: string|null}
     */
    private function validated(Request $request): array
    {
        $input = [
            'generateExactLabels' => $request->input('generateExactLabels'),
            'redirectUrl' => $this->nullableString($request->input('redirectUrl')),
            'certificateResolver' => $this->nullableString($request->input('certificateResolver')),
            'customErrorPage' => $this->nullableString($request->input('customErrorPage')),
        ];
        Validator::make($input, UpdateProxySettings::rules())->validate();

        return [...$input, 'generateExactLabels' => filter_var($input['generateExactLabels'], FILTER_VALIDATE_BOOLEAN)];
    }

    /**
     * Livewire sends an empty text field as null (ConvertEmptyStringsToNull).
     */
    private function nullableString(mixed $value): ?string
    {
        return is_string($value) && $value !== '' ? $value : null;
    }
}
