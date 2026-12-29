<?php

namespace App\Http\Controllers\Web\Resource;

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Service;
use App\Services\ImageScan\ImageScanPolicyResolver;
use App\Services\ImageScan\SecurityCard;
use App\Support\ResourceStartActivity;
use App\Support\StopProgress;
use App\View\Components\Services\Links as ServiceLinks;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\Request;

/**
 * The state of the resource layout that changes without a page load: what the Livewire headings, the status
 * components of the top breadcrumb, the sidebar dots, and the configuration checker re-render on their polls and
 * team events (ServiceStatusChanged, ServiceChecked, ApplicationConfigurationChanged).
 *
 * It is the `live` key of the `layout` prop, and the JSON of ResourceLayoutController::status().
 */
final class ResourceLive
{
    /**
     * @return array<string, mixed>
     */
    public static function props(ConfigurationResource $resolved, Request $request): array
    {
        if ($resolved->isCluster()) {
            return ClusterResourceLive::props($resolved, $request);
        }

        $resource = $resolved->resource;
        $resource->refresh();
        $resource->setRelation('environment', $resolved->environment);

        return [
            'status' => (string) ($resource->status ?? ''),
            'stopProgress' => self::stopProgress($resource),
            'starred' => self::starred($resource, $request),
            'restartLimit' => self::restartLimit($resource),
            'checker' => self::checker($resource, $request),
            ...match ($resolved->type) {
                'application' => self::application($resource, $resolved),
                'database' => self::database($resource),
                'service' => self::service($resource),
            },
        ];
    }

    /**
     * @return array<string, mixed>
     */
    private static function application(Application $application, ConfigurationResource $resolved): array
    {
        $server = $application->destination?->server;

        return [
            'buildPack' => $application->build_pack,
            'isSwarm' => (bool) $server?->isSwarm(),
            'needsComposeFile' => $application->needsComposeFile(),
            'containerPresent' => $application->container_present !== false,
            // StatusSummary: "Replicas (N)" when the application runs replicas.
            'containerName' => $application->statusContainerName(),
            'stoppedAfterRestartLimit' => $application->stoppedAfterRestartLimit(),
            // Heading: an archive site builds only from a new upload, so "without cache" is disabled.
            'isArchiveSource' => (bool) $application->is_archive_source,
            'links' => self::applicationLinks($application),
            // DeploymentDot (Deployment Logs) and ServerStatusBadge (Servers) of the sidebar.
            'deploying' => ApplicationDeploymentQueue::where('application_id', $application->id)->whereIn('status', ['in_progress', 'queued'])->exists(),
            'serverWarning' => match (true) {
                $application->server_status === false => 'One or more servers are unreachable or misconfigured.',
                $application->additional_servers()->exists() && str($application->status)->contains('degraded') => 'Application is in degraded state across multiple servers.',
                default => null,
            },
            'imageScanGate' => self::imageScanGate($application, $resolved),
        ];
    }

    /**
     * @return array<string, mixed>
     */
    private static function database(Model $database): array
    {
        $activity = self::runningActivity($database->uuid);

        return [
            'serverStatus' => (bool) $database->server_status,
            'isDeploymentProgress' => $activity !== null,
            'runningActivityId' => $activity?->id,
        ];
    }

    /**
     * @return array<string, mixed>
     */
    private static function service(Service $service): array
    {
        $activity = self::runningActivity($service->uuid);

        return [
            'isDeployable' => (bool) $service->isDeployable,
            'isDeploymentProgress' => $activity !== null,
            'runningActivityId' => $activity?->id,
            'links' => (new ServiceLinks($service))->links->values()->all(),
        ];
    }

    /**
     * StopProgress::of() for components/status-summary.blade.php: the seconds left at render time, so the countdown
     * does not depend on the clock of the browser.
     *
     * @return array{timeout: int, secondsLeft: int, startedAt: int}|null
     */
    private static function stopProgress(Model $resource): ?array
    {
        $progress = StopProgress::of($resource);
        if ($progress === null) {
            return null;
        }

        return [
            'timeout' => (int) $progress['timeout'],
            'secondsLeft' => max(0, (int) $progress['timeout'] - (now()->getTimestamp() - (int) $progress['started_at'])),
            'startedAt' => (int) $progress['started_at'],
        ];
    }

    public static function runningActivity(string $uuid): ?object
    {
        try {
            return ResourceStartActivity::latestRunning($uuid);
        } catch (\Throwable) {
            return null;
        }
    }

    public static function starred(Model $resource, Request $request): bool
    {
        $user = $request->user();

        return $user ? $user->stars()->where('starrable_type', $resource->getMorphClass())->where('starrable_id', $resource->id)->exists() : false;
    }

    /**
     * components/application/restart-limit-warning.blade.php.
     *
     * @return array{count: int}|null
     */
    private static function restartLimit(Model $resource): ?array
    {
        if (! method_exists($resource, 'stoppedAfterRestartLimit') || ! $resource->stoppedAfterRestartLimit()) {
            return null;
        }
        $restartLimit = method_exists($resource, 'restartLimitMaximum') ? $resource->restartLimitMaximum() : ($resource->max_restart_count ?? 0);

        return ['count' => (int) max($resource->restart_count ?? 0, $restartLimit)];
    }

    /**
     * Livewire Shared\ConfigurationChecker, with the conditions of its view.
     *
     * @return array<string, mixed>
     */
    public static function checker(Model $resource, Request $request): array
    {
        $missing = [];
        if ($resource instanceof Service) {
            $missing = $resource->missingRequiredEnvironmentVariables()->pluck('key')->values()->all();
        }

        $diff = [];
        if ($resource instanceof Application) {
            $configurationDiff = $resource->pendingDeploymentConfigurationDiff();
            $changed = $configurationDiff->isChanged();
            $diff = $configurationDiff->toArray();
            $redact = ! ($request->user()?->can('viewSensitive', $resource) ?? false);
            $diff['changes'] = self::redactHiddenChanges($diff['changes'] ?? [], $redact);
        } else {
            $changed = $resource->isConfigurationChanged();
        }

        $show = $changed && ! is_null($resource->config_hash) && ! $resource->isExited();

        return [
            'missingVariables' => $missing,
            'show' => $show,
            'hash' => $show ? ($resource instanceof Application ? $resource->deploymentConfigurationHash() : md5((string) $resource->config_hash)) : null,
            'diff' => $show ? $diff : [],
            'canRestart' => $resource instanceof Application && ($request->user()?->can('deploy', $resource) ?? false),
        ];
    }

    /**
     * ConfigurationChecker::redactHiddenChanges(): members never see environment values, Compose content, commands,
     * or configuration.
     *
     * @param  array<int, array<string, mixed>>  $changes
     * @return array<int, array<string, mixed>>
     */
    private static function redactHiddenChanges(array $changes, bool $redact): array
    {
        if (! $redact) {
            return $changes;
        }

        return collect($changes)
            ->map(function (array $change): array {
                $key = str((string) data_get($change, 'key'))->afterLast('.')->value();
                $isHidden = data_get($change, 'section') === 'environment'
                    || in_array($key, [...Application::COMMAND_AND_CONFIGURATION_ATTRIBUTES, 'docker_compose_raw', 'dockerfile', 'custom_labels', 'git_repository'], true);
                if (! $isHidden) {
                    return $change;
                }

                $change['old_display_value'] = data_get($change, 'old_display_value') === '-' ? '-' : '••••••••';
                $change['new_display_value'] = data_get($change, 'new_display_value') === '-' ? '-' : '••••••••';
                $change['old_full_value'] = null;
                $change['new_full_value'] = null;
                $change['expandable'] = false;
                $change['display_summary'] = data_get($change, 'type') === 'changed' ? 'Changed' : null;

                return $change;
            })
            ->all();
    }

    /**
     * Livewire Application\Heading::imageScanGate().
     *
     * @return array{result: array<string, mixed>, action: ?string, vulnerabilitiesUrl: string, deploymentUrl: string}|null
     */
    private static function imageScanGate(Application $application, ConfigurationResource $resolved): ?array
    {
        if (! ImageScanPolicyResolver::isAllowedFor($application)) {
            return null;
        }

        $deployment = ApplicationDeploymentQueue::query()
            ->where('application_id', $application->id)
            ->where('pull_request_id', 0)
            ->orderByDesc('id')
            ->first(['id', 'deployment_uuid', 'status', 'scan_gate_result']);

        if (! $deployment || (! $deployment->isImageScanBlocked() && ! $deployment->isImageScanSkipped())) {
            return null;
        }

        $parameters = $resolved->routeParameters();

        return [
            'result' => (array) $deployment->scan_gate_result,
            'action' => $deployment->isImageScanBlocked() ? SecurityCard::gateAction($application, $deployment)['sentence'] ?? null : null,
            'vulnerabilitiesUrl' => route('project.application.vulnerabilities', $parameters, absolute: false),
            'deploymentUrl' => route('project.application.deployment.show', [...$parameters, 'deployment_uuid' => $deployment->deployment_uuid], absolute: false),
        ];
    }

    /**
     * components/applications/links.blade.php: the entries of the Links menu, or null for "No links available".
     *
     * @return list<array{href: string, label: string, badge: array{class: string, text: string}|null, git: string|null}>|null
     */
    private static function applicationLinks(Application $application): ?array
    {
        $productionUrls = $application->publicUrls();
        $composeDomains = collect(json_decode((string) $application->docker_compose_domains));
        $previews = data_get($application, 'previews', collect());
        $hasLinks = (count($productionUrls) > 0
                || $composeDomains->contains(fn ($fqdn) => ! empty(data_get($fqdn, 'domain')))
                || $previews->count() > 0
                || data_get($application, 'ports_mappings_array'))
            && data_get($application, 'settings.is_raw_compose_deployment_enabled') !== true;
        if (! $hasLinks) {
            return null;
        }

        $production = ['class' => 'deployment-badge-production', 'text' => 'Production'];
        $links = [];
        $add = function (string $href, string $label, ?array $badge = null, ?string $git = null) use (&$links): void {
            $links[] = ['href' => $href, 'label' => $label, 'badge' => $badge, 'git' => $git];
        };

        if ($branch = data_get($application, 'gitBranchLocation')) {
            $add($branch, 'Git Repository', null, $application->source?->getMorphClass() ?? '');
        }
        if ($application->build_pack === 'dockercompose') {
            foreach ($composeDomains as $fqdn) {
                foreach (data_get($fqdn, 'domain') ? explode(',', data_get($fqdn, 'domain')) : [] as $domain) {
                    $add(getFqdnWithoutPort($domain), getFqdnWithoutPort($domain), $production);
                }
            }
        }
        foreach ($productionUrls as $fqdn) {
            $add(getFqdnWithoutPort($fqdn), getFqdnWithoutPort($fqdn), $production);
        }
        foreach ($previews as $preview) {
            $badge = ['class' => 'deployment-badge-preview', 'text' => 'PR #'.data_get($preview, 'pull_request_id')];
            if ($application->build_pack === 'dockercompose') {
                foreach (collect(json_decode((string) $preview->docker_compose_domains)) as $fqdn) {
                    foreach (data_get($fqdn, 'domain') ? explode(',', data_get($fqdn, 'domain')) : [] as $domain) {
                        $add(getFqdnWithoutPort($domain), getFqdnWithoutPort($domain), $badge);
                    }
                }
            } elseif (data_get($preview, 'fqdn')) {
                $add(getFqdnWithoutPort(data_get($preview, 'fqdn')), getFqdnWithoutPort(data_get($preview, 'fqdn')), $badge);
            }
        }
        foreach (data_get($application, 'ports_mappings_array') ?: [] as $port) {
            $hostPort = explode(':', $port)[0];
            $server = $application->destination->server;
            if ($server->id === 0) {
                $add("http://localhost:{$hostPort}", "Port {$port}");

                continue;
            }
            $host = formatHostForUrl($server->ip);
            $add("http://{$host}:{$hostPort}", "{$host}:{$hostPort}");
            foreach ($application->additional_servers as $additional) {
                $additionalHost = formatHostForUrl($additional->ip);
                $add("http://{$additionalHost}:{$hostPort}", "{$additionalHost}:{$hostPort}");
            }
        }

        return $links;
    }
}
