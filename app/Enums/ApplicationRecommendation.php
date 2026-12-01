<?php

namespace App\Enums;

use App\Models\Application;
use Illuminate\Support\Collection;

/**
 * Settings that Coolify recommends for an application, shown in the Recommendations section of its General page.
 * The values are stored in application_settings.dismissed_recommendations, so do not rename them.
 */
enum ApplicationRecommendation: string
{
    case UseBuildSecrets = 'use-build-secrets';
    case UseRailpack = 'use-railpack';
    case UseProxyRetry = 'use-proxy-retry';

    /**
     * Recommendations that apply to the application, are not done yet, and are not dismissed.
     *
     * @return Collection<int, self>
     */
    public static function openFor(Application $application): Collection
    {
        return self::unsatisfiedFor($application)
            ->reject(fn (self $recommendation): bool => $recommendation->isDismissedFor($application))
            ->values();
    }

    /**
     * @return Collection<int, self>
     */
    public static function dismissedFor(Application $application): Collection
    {
        return self::unsatisfiedFor($application)
            ->filter(fn (self $recommendation): bool => $recommendation->isDismissedFor($application))
            ->values();
    }

    /**
     * @return Collection<int, self>
     */
    private static function unsatisfiedFor(Application $application): Collection
    {
        return collect(self::cases())
            ->filter(fn (self $recommendation): bool => $recommendation->appliesTo($application) && ! $recommendation->isSatisfied($application));
    }

    public function title(): string
    {
        return match ($this) {
            self::UseBuildSecrets => 'Use build secrets',
            self::UseRailpack => 'Switch from Nixpacks to Railpack',
            self::UseProxyRetry => 'Retry failed requests on another container',
        };
    }

    public function why(Application $application): string
    {
        return match ($this) {
            self::UseBuildSecrets => collect([
                'Build-time variables are passed to the build as build arguments. Docker saves their values in the image history, so anyone who can read the image can read them.',
                filled($application->docker_registry_image_name)
                    ? "This application pushes its image to {$application->docker_registry_image_name}, so the values ship with the image."
                    : null,
                'With build secrets, the values are available only inside RUN instructions, as environment variables. A Dockerfile that uses them in FROM, COPY, WORKDIR, or other instructions gets empty values there.',
            ])->filter()->implode(' '),
            self::UseRailpack => config('deprecations.nixpacks').' Railpack reads RAILPACK_* variables and railpack.json, not NIXPACKS_* variables or nixpacks.toml. Check them before you redeploy.',
            self::UseProxyRetry => 'The container labels of this application were made by an older version of Coolify. The current labels tell the proxy to send a request to another container when the connection fails, so a rolling update does not cause failed requests. The fix makes the labels again from the current settings. With Traefik, the next deployment stops the old container at once, without the stop grace period.',
        };
    }

    /**
     * The callout type that shows the recommendation: danger or warning.
     */
    public function severity(Application $application): string
    {
        return match ($this) {
            self::UseBuildSecrets => filled($application->docker_registry_image_name) ? 'danger' : 'warning',
            self::UseRailpack, self::UseProxyRetry => 'warning',
        };
    }

    public function appliesTo(Application $application): bool
    {
        return match ($this) {
            self::UseBuildSecrets => in_array($application->build_pack, ['dockerfile', 'nixpacks', 'dockercompose'], true)
                && ! ($application->build_pack === 'dockercompose' && $application->settings?->is_raw_compose_deployment_enabled)
                && ($application->environment_variables()->withoutBuildpackControlVariables()->where('is_buildtime', true)->exists()
                    || $application->environment_variables_preview()->withoutBuildpackControlVariables()->where('is_buildtime', true)->exists()),
            self::UseRailpack => $application->build_pack === 'nixpacks',
            // Only read-only labels are made again by Coolify. Docker Compose applications use other labels.
            self::UseProxyRetry => $application->build_pack !== 'dockercompose'
                && filled($application->fqdn)
                && filled($application->custom_labels)
                && $application->settings?->is_container_label_readonly_enabled
                && in_array($application->destination?->server?->proxyType(), [ProxyTypes::TRAEFIK->value, ProxyTypes::CADDY->value], true),
        };
    }

    public function isSatisfied(Application $application): bool
    {
        return match ($this) {
            self::UseBuildSecrets => (bool) $application->settings?->use_build_secrets,
            self::UseRailpack => $application->build_pack === 'railpack',
            self::UseProxyRetry => str((string) base64_decode((string) $application->custom_labels))
                ->contains(["traefik.http.middlewares.retry-{$application->uuid}.retry.attempts=", '_reverse_proxy.lb_try_duration=']),
        };
    }

    public function isDismissedFor(Application $application): bool
    {
        return in_array($this->value, $application->settings?->dismissed_recommendations ?? [], true);
    }

    public function fixLabel(): string
    {
        return match ($this) {
            self::UseBuildSecrets => 'Turn on build secrets',
            self::UseRailpack => 'Switch to Railpack',
            self::UseProxyRetry => 'Update labels',
        };
    }

    public function fixNeedsConfirmation(): bool
    {
        return match ($this) {
            self::UseBuildSecrets => false,
            self::UseRailpack => true,
            self::UseProxyRetry => false,
        };
    }

    /**
     * Changes the application and its settings in memory. The caller authorizes and saves both.
     */
    public function applyFix(Application $application): void
    {
        match ($this) {
            self::UseBuildSecrets => $application->settings->use_build_secrets = true,
            self::UseRailpack => $this->switchToRailpack($application),
            self::UseProxyRetry => $application->custom_labels = base64_encode(implode("\n", generateLabelsApplication($application))),
        };
    }

    private function switchToRailpack(Application $application): void
    {
        $application->build_pack = 'railpack';

        // Same as a build pack change on the General page: read-only labels follow the build pack.
        if ($application->settings->is_container_label_readonly_enabled) {
            $application->custom_labels = base64_encode(implode("\n", generateLabelsApplication($application)));
        }
    }
}
