<?php

namespace App\Actions\Proxy;

use App\Enums\ProxyTypes;
use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The Traefik and Caddy version warnings of the proxy configuration page. The Livewire page (Livewire\Server\Proxy)
 * and its Svelte version (Web\Server\ServerProxyController) use this action.
 *
 * `$proxySettings` is the loaded proxy compose file (null before it is loaded or for a user who cannot edit it).
 */
class GetProxyVersionWarnings
{
    use AsAction;

    /** The versions.json data of this request (one read per instance). */
    private ?array $versionsData = null;

    /**
     * @return array{traefikVersionForWarning: string|null, latestTraefikVersion: string|null, isTraefikOutdated: bool, newerTraefikBranchAvailable: string|null, latestNewerTraefikVersion: string|null, outdatedCaddyImage: string|null}
     */
    public function handle(Server $server, ?string $proxySettings): array
    {
        return [
            'traefikVersionForWarning' => $this->traefikVersionForWarning($server),
            'latestTraefikVersion' => $this->latestTraefikVersion($server),
            'isTraefikOutdated' => $this->isTraefikOutdated($server),
            'newerTraefikBranchAvailable' => $this->newerTraefikBranchAvailable($server, $proxySettings),
            'latestNewerTraefikVersion' => $this->latestNewerTraefikVersion($server, $proxySettings),
            'outdatedCaddyImage' => $server->outdatedCaddyProxyImage(),
        ];
    }

    /**
     * Get Traefik versions from cached data with in-memory optimization.
     * Returns array like: ['v3.5' => '3.5.6', 'v3.6' => '3.6.2']
     */
    public function traefikVersions(): ?array
    {
        if ($this->versionsData !== null) {
            return data_get($this->versionsData, 'traefik');
        }

        // Load from global cached helper (Redis + filesystem)
        $versionsData = get_versions_data();
        if (! $versionsData) {
            return null;
        }

        $this->versionsData = $versionsData;
        $traefikVersions = data_get($versionsData, 'traefik');

        return is_array($traefikVersions) ? $traefikVersions : null;
    }

    public function traefikVersionForWarning(Server $server): ?string
    {
        if ($server->detected_traefik_version) {
            return $server->detected_traefik_version;
        }

        if ($server->proxy->get('status') !== 'running' || $server->hasPendingProxyConfiguration()) {
            return null;
        }

        $configuration = $server->proxy->get('last_saved_proxy_configuration');
        if (! is_string($configuration) || ! preg_match('/^\s*image:\s*[\'\"]?traefik:(v?\d+\.\d+(?:\.\d+)?|latest)[\'\"]?\s*$/mi', $configuration, $matches)) {
            return null;
        }

        return $matches[1];
    }

    /**
     * Get the latest Traefik version for this server's current branch.
     *
     * This compares the server's detected version against available versions
     * in versions.json to determine the latest patch for the current branch,
     * or the newest available version if no current version is detected.
     */
    public function latestTraefikVersion(Server $server): ?string
    {
        try {
            $traefikVersions = $this->traefikVersions();

            if (! $traefikVersions) {
                return null;
            }

            // Get this server's current version
            $currentVersion = $this->traefikVersionForWarning($server);

            // If we have a current version, try to find matching branch
            if ($currentVersion && $currentVersion !== 'latest') {
                $current = ltrim($currentVersion, 'v');
                if (preg_match('/^(\d+\.\d+)/', $current, $matches)) {
                    $branch = "v{$matches[1]}";
                    if (isset($traefikVersions[$branch])) {
                        $version = $traefikVersions[$branch];

                        return str_starts_with($version, 'v') ? $version : "v{$version}";
                    }
                }
            }

            // Return the newest available version
            $newestVersion = collect($traefikVersions)
                ->map(fn ($v) => ltrim($v, 'v'))
                ->sortBy(fn ($v) => $v, SORT_NATURAL)
                ->last();

            return $newestVersion ? "v{$newestVersion}" : null;
        } catch (\Throwable $e) {
            return null;
        }
    }

    public function isTraefikOutdated(Server $server): bool
    {
        if ($server->proxyType() !== ProxyTypes::TRAEFIK->value) {
            return false;
        }

        $currentVersion = $this->traefikVersionForWarning($server);
        if (! $currentVersion || $currentVersion === 'latest') {
            return false;
        }

        $latestVersion = $this->latestTraefikVersion($server);
        if (! $latestVersion) {
            return false;
        }

        // Compare versions (strip 'v' prefix)
        $current = ltrim($currentVersion, 'v');
        $latest = ltrim($latestVersion, 'v');

        return version_compare($current, $latest, '<');
    }

    /**
     * Check if a newer Traefik branch (minor version) is available for this server.
     * Returns the branch identifier (e.g., "v3.6") if a newer branch exists.
     */
    public function newerTraefikBranchAvailable(Server $server, ?string $proxySettings): ?string
    {
        try {
            if ($server->proxyType() !== ProxyTypes::TRAEFIK->value) {
                return null;
            }

            // Get this server's current version
            $currentVersion = $this->traefikVersionForWarning($server);
            if (! $currentVersion || $currentVersion === 'latest') {
                return null;
            }

            $configuredBranch = self::configuredTraefikBranch($server, $proxySettings);

            // Check if we have outdated info stored for this server (faster than computing)
            $outdatedInfo = $server->traefik_outdated_info;
            $storedCurrentVersion = ltrim((string) data_get($outdatedInfo, 'current'), 'v');
            $detectedCurrentVersion = ltrim($currentVersion, 'v');
            if ($storedCurrentVersion === $detectedCurrentVersion && data_get($outdatedInfo, 'type') === 'minor_upgrade') {
                // Use the upgrade_target field if available (e.g., "v3.6")
                if (isset($outdatedInfo['upgrade_target'])) {
                    $upgradeTarget = str_starts_with($outdatedInfo['upgrade_target'], 'v')
                        ? $outdatedInfo['upgrade_target']
                        : "v{$outdatedInfo['upgrade_target']}";

                    if ($configuredBranch && version_compare($configuredBranch, ltrim($upgradeTarget, 'v'), '>=')) {
                        return null;
                    }

                    return $upgradeTarget;
                }
            }

            // Fallback: compute from cached versions data
            $traefikVersions = $this->traefikVersions();

            if (! $traefikVersions) {
                return null;
            }

            // Extract current branch (e.g., "3.5" from "3.5.6")
            $current = ltrim($currentVersion, 'v');
            if (! preg_match('/^(\d+\.\d+)/', $current, $matches)) {
                return null;
            }

            $currentBranch = $matches[1];

            // Find the newest branch that's greater than current
            $newestBranch = null;
            foreach ($traefikVersions as $branch => $version) {
                $branchNum = ltrim($branch, 'v');
                if (version_compare($branchNum, $currentBranch, '>')) {
                    if (! $newestBranch || version_compare($branchNum, $newestBranch, '>')) {
                        $newestBranch = $branchNum;
                    }
                }
            }

            if (! $newestBranch || ($configuredBranch && version_compare($configuredBranch, $newestBranch, '>='))) {
                return null;
            }

            return "v{$newestBranch}";
        } catch (\Throwable $e) {
            return null;
        }
    }

    public function latestNewerTraefikVersion(Server $server, ?string $proxySettings): ?string
    {
        $branch = $this->newerTraefikBranchAvailable($server, $proxySettings);
        $version = $branch ? ($this->traefikVersions()[$branch] ?? null) : null;

        return $version ? 'v'.ltrim($version, 'v') : null;
    }

    /**
     * Clears the stored minor upgrade warning once the loaded configuration already uses the upgrade target.
     */
    public static function clearAppliedTraefikBranchWarning(Server $server, ?string $proxySettings): void
    {
        $outdatedInfo = $server->traefik_outdated_info;

        if (data_get($outdatedInfo, 'type') !== 'minor_upgrade') {
            return;
        }

        $configuredBranch = self::configuredTraefikBranch($server, $proxySettings);
        $upgradeTarget = ltrim((string) data_get($outdatedInfo, 'upgrade_target'), 'v');

        if (! $configuredBranch || ! $upgradeTarget || version_compare($configuredBranch, $upgradeTarget, '<')) {
            return;
        }

        Server::query()
            ->whereKey($server->id)
            ->where('traefik_outdated_info->type', data_get($outdatedInfo, 'type'))
            ->where('traefik_outdated_info->current', data_get($outdatedInfo, 'current'))
            ->where('traefik_outdated_info->upgrade_target', data_get($outdatedInfo, 'upgrade_target'))
            ->update(['traefik_outdated_info' => null]);
    }

    private static function configuredTraefikBranch(Server $server, ?string $proxySettings): ?string
    {
        if ($server->proxy->get('status') !== 'running' || $server->hasPendingProxyConfiguration()) {
            return null;
        }

        if (! is_string($proxySettings)) {
            return null;
        }

        if (! preg_match('/^\s*image:\s*[\'\"]?traefik:v?(\d+\.\d+)(?:\.\d+)?[\'\"]?\s*$/mi', $proxySettings, $matches)) {
            return null;
        }

        return $matches[1];
    }
}
