<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Proxy\GetProxyConfiguration;
use App\Actions\Proxy\GetProxyVersionWarnings;
use App\Actions\Proxy\UpdateProxySettings;
use App\Enums\ProxyTypes;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithToasts;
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
                'warnings' => GetProxyVersionWarnings::run($server, null),
            ],
            'form' => [
                'generateExactLabels' => (bool) ($server->settings->generate_exact_labels ?? false),
                'redirectEnabled' => (bool) data_get($server, 'proxy.redirect_enabled', true),
                'redirectUrl' => data_get($server, 'proxy.redirect_url'),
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
            'warnings' => GetProxyVersionWarnings::run($server->refresh(), is_string($proxySettings) ? $proxySettings : null),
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
            return $this->toasts([], ['configuration' => null, 'warnings' => GetProxyVersionWarnings::run($server, null)]);
        }

        try {
            $configuration = GetProxyConfiguration::run($server);
            GetProxyVersionWarnings::clearAppliedTraefikBranchWarning($server, $configuration);
        } catch (\Throwable $e) {
            return $this->errorToast($e, ['configuration' => null, 'warnings' => GetProxyVersionWarnings::run($server, null)]);
        }

        return $this->toasts([], ['configuration' => $configuration, 'warnings' => GetProxyVersionWarnings::run($server->refresh(), $configuration)]);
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
            'warnings' => GetProxyVersionWarnings::run($server, $configuration),
        ]);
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
