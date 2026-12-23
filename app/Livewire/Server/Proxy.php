<?php

namespace App\Livewire\Server;

use App\Actions\Proxy\GetProxyConfiguration;
use App\Actions\Proxy\GetProxyVersionWarnings;
use App\Actions\Proxy\UpdateProxySettings;
use App\Models\ProxyConfigurationVersion;
use App\Models\Server;
use App\Traits\ListensToTeamChannel;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Component;

class Proxy extends Component
{
    use AuthorizesRequests;
    use ListensToTeamChannel;

    public Server $server;

    public ?string $selectedProxy = null;

    public $proxySettings = null;

    public bool $redirectEnabled = true;

    public ?string $redirectUrl = null;

    public int $unknownHostStatus = Server::LEGACY_UNKNOWN_HOST_STATUS;

    public ?string $customErrorPage = null;

    public bool $generateExactLabels = false;

    public ?string $certificateResolver = null;

    /**
     * The version warnings of this request; it caches the versions.json data.
     */
    protected ?GetProxyVersionWarnings $versionWarnings = null;

    public function getListeners()
    {
        return [
            'saveConfiguration' => 'submit',
            ...$this->teamChannelListeners([
                'ProxyStatusChangedUI' => '$refresh',
            ]),
        ];
    }

    protected function rules()
    {
        return UpdateProxySettings::rules();
    }

    public function mount()
    {
        $this->selectedProxy = $this->server->proxyType();
        $this->redirectEnabled = data_get($this->server, 'proxy.redirect_enabled', true);
        $this->redirectUrl = data_get($this->server, 'proxy.redirect_url');
        $this->unknownHostStatus = $this->server->unknownHostStatus();
        $this->customErrorPage = $this->server->proxy_error_page;
        $this->syncData();
        $this->clearAppliedTraefikBranchWarning();
    }

    private function syncData(): void
    {
        $this->generateExactLabels = $this->server->settings->generate_exact_labels ?? false;
        $this->certificateResolver = $this->server->settings->traefik_certificate_resolver;
    }

    public function getConfigurationFilePathProperty(): string
    {
        return rtrim($this->server->proxyPath(), '/').'/docker-compose.yml';
    }

    public function changeProxy()
    {
        try {
            $this->authorize('update', $this->server);
            $this->server->proxy = null;
            $this->server->detected_traefik_version = null;
            $this->server->traefik_outdated_info = null;
            $this->server->save();

            $this->dispatch('reloadWindow');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function selectProxy($proxy_type)
    {
        try {
            $this->authorize('update', $this->server);
            $this->server->changeProxy($proxy_type, async: false);
            $this->selectedProxy = $this->server->proxy->type;

            $this->dispatch('reloadWindow');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function instantSave()
    {
        try {
            $this->authorize('update', $this->server);
            $this->validate();
            UpdateProxySettings::run($this->server, $this->generateExactLabels, $this->certificateResolver);
            $this->dispatch('success', 'Settings saved.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function instantSaveRedirect()
    {
        try {
            $this->authorize('update', $this->server);
            UpdateProxySettings::saveRedirectEnabled($this->server, $this->redirectEnabled);
            $this->dispatch('success', 'Proxy configuration saved.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function instantSaveUnknownHostStatus(): void
    {
        try {
            $this->authorize('update', $this->server);
            $this->validate(['unknownHostStatus' => 'required|integer|in:404,503']);
            UpdateProxySettings::saveUnknownHostStatus($this->server, $this->unknownHostStatus);
            $this->dispatch('success', 'Proxy configuration saved.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function resetCustomErrorPage(): void
    {
        try {
            $this->authorize('update', $this->server);
            UpdateProxySettings::resetCustomErrorPage($this->server);
            $this->customErrorPage = null;
            $this->dispatch('success', 'Default error page restored.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->server);
            $this->validate();
            UpdateProxySettings::saveConfiguration($this->server, $this->proxySettings, $this->redirectUrl, $this->customErrorPage, $this->generateExactLabels, $this->certificateResolver);
            $this->dispatch('refreshServerShow');
            $this->dispatch('success', 'Proxy configuration saved.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function resetProxyConfiguration()
    {
        try {
            $this->authorize('update', $this->server);
            // Explicitly regenerate default configuration
            $this->proxySettings = GetProxyConfiguration::run($this->server, forceRegenerate: true);
            UpdateProxySettings::saveDefaultConfiguration($this->server, $this->proxySettings);
            $this->dispatch('refreshServerShow');
            $this->dispatch('success', 'Proxy configuration reset to default.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * The file can hold secrets; non-editors get no content instead of a 403 because x-init calls this.
     */
    public function loadProxyConfiguration()
    {
        try {
            if (! auth()->user()?->can('update', $this->server)) {
                $this->proxySettings = null;

                return;
            }

            $this->proxySettings = GetProxyConfiguration::run($this->server);
            $this->clearAppliedTraefikBranchWarning();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Saved versions of the proxy file, without their content. Only editors see them, as with the file itself.
     *
     * @return Collection<int, ProxyConfigurationVersion>
     */
    public function getConfigurationVersionsProperty(): Collection
    {
        return UpdateProxySettings::configurationVersions($this->server, auth()->user());
    }

    /**
     * @return array{original: string, modified: string, label: string}
     */
    public function showConfigurationVersionDiff(string $uuid): array
    {
        $this->authorize('update', $this->server);
        $version = $this->findConfigurationVersion($uuid);

        return [
            'original' => $version->configuration,
            'modified' => (string) $this->server->proxy->get('last_saved_proxy_configuration'),
            'label' => $version->created_at->format('Y-m-d H:i:s').' · '.substr($version->hash, 0, 8),
        ];
    }

    public function restoreConfigurationVersion(string $uuid)
    {
        $this->authorize('update', $this->server);
        $version = $this->findConfigurationVersion($uuid);

        try {
            UpdateProxySettings::restoreConfigurationVersion($this->server, $version);
            $this->proxySettings = $version->configuration;
            $this->dispatch('refreshServerShow');
            $this->dispatch('success', 'Proxy configuration restored. Restart the proxy to apply it.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    private function findConfigurationVersion(string $uuid): ProxyConfigurationVersion
    {
        return UpdateProxySettings::findConfigurationVersion($this->server, $uuid);
    }

    public function getTraefikVersionForWarningProperty(): ?string
    {
        return $this->versionWarnings()->traefikVersionForWarning($this->server);
    }

    /**
     * Get the latest Traefik version for this server's current branch.
     */
    public function getLatestTraefikVersionProperty(): ?string
    {
        return $this->versionWarnings()->latestTraefikVersion($this->server);
    }

    public function getIsTraefikOutdatedProperty(): bool
    {
        return $this->versionWarnings()->isTraefikOutdated($this->server);
    }

    /**
     * Check if a newer Traefik branch (minor version) is available for this server.
     * Returns the branch identifier (e.g., "v3.6") if a newer branch exists.
     */
    public function getNewerTraefikBranchAvailableProperty(): ?string
    {
        return $this->versionWarnings()->newerTraefikBranchAvailable($this->server, is_string($this->proxySettings) ? $this->proxySettings : null);
    }

    public function getLatestNewerTraefikVersionProperty(): ?string
    {
        return $this->versionWarnings()->latestNewerTraefikVersion($this->server, is_string($this->proxySettings) ? $this->proxySettings : null);
    }

    /**
     * One instance per request: it reads versions.json once.
     */
    private function versionWarnings(): GetProxyVersionWarnings
    {
        return $this->versionWarnings ??= new GetProxyVersionWarnings;
    }

    private function clearAppliedTraefikBranchWarning(): void
    {
        GetProxyVersionWarnings::clearAppliedTraefikBranchWarning($this->server, is_string($this->proxySettings) ? $this->proxySettings : null);
    }
}
