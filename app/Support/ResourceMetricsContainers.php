<?php

namespace App\Support;

use App\Models\Application;
use Illuminate\Database\Eloquent\Model;

/**
 * The containers of a Docker Compose application for the Metrics page (Livewire Project\Shared\Metrics and
 * Sections\MetricsSection): Sentinel records metrics per container, so a Compose application picks one.
 */
class ResourceMetricsContainers
{
    public static function isDockerCompose(Model $resource): bool
    {
        return $resource instanceof Application && $resource->build_pack === 'dockercompose';
    }

    /**
     * Docker Compose containers are recreated on every deployment, so a refresh can briefly find
     * none of them running, and a status check in that gap can mark the application exited.
     * Compose applications count as running unless their status is exited and no deployment is
     * queued or in progress, which keeps the charts and the live refresh in place until the
     * containers are back.
     */
    public static function isRunning(Model $resource): bool
    {
        if (self::isDockerCompose($resource)) {
            return ! str($resource->status)->startsWith('exited') || $resource->isDeploymentInprogress();
        }

        return str($resource->status)->contains('running');
    }

    /**
     * Running containers of a Docker Compose application: Compose service names keyed by Sentinel container name.
     *
     * @return array<string, string>
     */
    public static function running(Application $application): array
    {
        $server = $application->destination->server;
        $containers = $server->isFunctional()
            ? getCurrentApplicationContainerStatus($server, $application, 0)
            : collect();

        return mapComposeContainersToMetricsNames($containers);
    }

    /**
     * The requested container when it runs, else the first running one.
     *
     * @param  array<string, string>  $containers
     */
    public static function choose(array $containers, ?string $requested): ?string
    {
        if (array_key_exists($requested ?? '', $containers)) {
            return $requested;
        }

        return array_key_first($containers);
    }
}
