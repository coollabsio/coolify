<?php

namespace App\Http\Controllers\Web\Resource;

use App\Actions\Node\ReadImageArchitectures;
use App\Models\NodeContainer;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Support\ClusterLifecycle;
use Illuminate\Http\Request;

/**
 * The state of the cluster application and cluster stack pages that changes without a page load: `live` in the layout
 * (ClusterResourceLayout) and the JSON of ResourceLayoutController::status(), which
 * components/resource/ClusterResourceLayout.svelte polls. The Livewire versions are the polled headings of
 * Project\{ClusterApplication,ClusterStack}\Show, ClusterStatus, and ConfigurationChecker.
 */
final class ClusterResourceLive
{
    /**
     * @return array<string, mixed>
     */
    public static function props(ConfigurationResource $resolved, Request $request): array
    {
        /** @var NodeWorkload|NodeStack $resource */
        $resource = $resolved->resource;
        $resource->refresh();
        $resource->setRelation('project', $resolved->project);
        $resource->setRelation('environment', $resolved->environment);

        return $resource instanceof NodeStack ? self::stack($resource) : self::workload($resource, $request);
    }

    /**
     * @return array<string, mixed>
     */
    private static function workload(NodeWorkload $workload, Request $request): array
    {
        $status = $workload->statusSummary();
        // The top bar of a stack service shows its stack, which has no star.
        $stack = $workload->node_stack_id === null ? null : $workload->stack;
        $architecture = ReadImageArchitectures::warning($workload);
        $previewParent = $workload->isPreview() ? $workload->previewOf : null;

        return [
            'status' => $status,
            'isRunning' => str_starts_with($status, 'running'),
            'containerPresent' => NodeContainer::query()
                ->where('node_workload_id', $workload->id)
                ->whereIn('node_id', $workload->nodes->modelKeys())
                ->where('is_managed', true)
                ->exists(),
            'barStatus' => $stack === null ? $status : $stack->statusSummary(),
            'starred' => $stack === null ? ResourceLive::starred($workload, $request) : null,
            'deployingUrl' => ClusterLifecycle::runningDeploymentUrl($workload, absolute: false),
            'links' => self::workloadLinks($workload),
            'checker' => ResourceLive::checker($workload, $request),
            'callouts' => [
                'socketServers' => $workload->node_stack_id !== null && $workload->mountsContainerSocket()
                    ? $workload->nodes->pluck('name')->unique()->sort()->values()->all()
                    : null,
                'architecture' => $architecture === null ? null : ['image' => $architecture['image'], 'error' => $architecture['error']],
                'preview' => $previewParent === null ? null : [
                    'number' => $workload->pull_request_id,
                    'url' => $workload->pull_request_url ?: null,
                    'parentName' => $previewParent->name,
                    'parentHref' => route('project.cluster-application.previews', [
                        'project_uuid' => $workload->project->uuid,
                        'environment_uuid' => $workload->environment->uuid,
                        'workload_uuid' => $previewParent->uuid,
                    ], absolute: false),
                ],
            ],
        ];
    }

    /**
     * @return array<string, mixed>
     */
    private static function stack(NodeStack $stack): array
    {
        $status = $stack->statusSummary();
        $isDeploying = in_array($stack->deploy_status, ['queued', 'deploying'], true);
        $workloads = NodeWorkload::query()->where('node_stack_id', $stack->id)->with('nodes')->orderBy('id')->get();

        return [
            'status' => $status,
            'isRunning' => ! in_array($status, ['exited', 'not deployed'], true),
            'containerPresent' => false,
            'barStatus' => $status,
            'starred' => null,
            'deployingUrl' => $isDeploying ? route('project.cluster-stack.deployments', [
                'project_uuid' => $stack->project->uuid,
                'environment_uuid' => $stack->environment->uuid,
                'stack_uuid' => $stack->uuid,
            ], absolute: false) : null,
            'links' => self::stackLinks($stack, $workloads),
            'checker' => null,
            'callouts' => [
                'deployError' => $stack->deploy_status === 'failed' && filled($stack->deploy_error) ? $stack->deploy_error : null,
                'isDeploying' => $isDeploying,
                'socketServices' => $workloads->filter(fn (NodeWorkload $workload): bool => $workload->mountsContainerSocket())
                    ->map(fn (NodeWorkload $workload): array => ['service' => $workload->stack_service, 'server' => $workload->nodes->first()?->name])
                    ->values()
                    ->all(),
            ],
        ];
    }

    /**
     * components/cluster-applications/links.blade.php of a cluster application. Pass `$certificates` when a list has many
     * rows, so that each row does not query the clusters.
     *
     * @param  array<string, mixed>|null  $certificates  By host; null: the certificates of the application.
     * @return list<array{badge: string, muted: bool, text: string, href: ?string, external: bool, service: ?string}>
     */
    public static function workloadLinks(NodeWorkload $workload, ?array $certificates = null): array
    {
        $stack = $workload->node_stack_id === null ? null : $workload->stack;
        $rows = [];
        // The link to the stack page comes first.
        if ($stackLink = $stack?->link()) {
            $rows[] = self::link('Stack', 'Open '.$stack->name, $stackLink, muted: true, external: false);
        }
        $rows[] = $workload->internal_dns_name
            ? self::link('Internal mesh', "{$workload->internal_dns_name}.default.coolify.internal", "http://{$workload->internal_dns_name}.default.coolify.internal")
            : self::link('Internal mesh', 'Pending', muted: true);
        if ($stack !== null) {
            $rows[] = self::link('Stack', strtolower((string) $workload->stack_service).'.'.$stack->searchDomain());
        }

        return [...$rows, ...self::domainLinks($workload, certificates: $certificates)];
    }

    /**
     * links.blade.php of a cluster stack: the links of every service.
     *
     * @param  iterable<NodeWorkload>  $workloads
     * @return list<array{badge: string, muted: bool, text: string, href: ?string, external: bool, service: ?string}>
     */
    private static function stackLinks(NodeStack $stack, iterable $workloads): array
    {
        $rows = [];
        foreach ($workloads as $workload) {
            $rows[] = self::link('Stack', strtolower((string) $workload->stack_service).'.'.$stack->searchDomain(), service: $workload->stack_service);
            array_push($rows, ...self::domainLinks($workload, $workload->stack_service));
        }

        return $rows;
    }

    /**
     * @return list<array{badge: string, muted: bool, text: string, href: ?string, external: bool, service: ?string}>
     */
    private static function domainLinks(NodeWorkload $workload, ?string $service = null, ?array $certificates = null): array
    {
        $certificates ??= $workload->domainCertificates();

        return array_map(function (array $route) use ($certificates, $service): array {
            $servesHttps = $route['scheme'] === 'https' && NodeWorkload::servesHttps($certificates[$route['host']] ?? null);
            $url = ($servesHttps ? 'https://' : 'http://').$route['host'].$route['path'];

            return self::link('External', $url, $url, service: $service);
        }, array_values($workload->domain_routes ?? []));
    }

    /**
     * @return array{badge: string, muted: bool, text: string, href: ?string, external: bool, service: ?string}
     */
    private static function link(string $badge, string $text, ?string $href = null, bool $muted = false, bool $external = true, ?string $service = null): array
    {
        return ['badge' => $badge, 'muted' => $muted, 'text' => $text, 'href' => $href, 'external' => $external, 'service' => $service];
    }
}
