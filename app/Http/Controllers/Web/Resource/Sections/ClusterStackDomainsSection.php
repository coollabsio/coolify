<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\Sections\ClusterStack\RunsClusterStackActions;
use App\Models\NodeStack;
use App\Models\User;
use App\Support\ClusterStackData;
use App\Support\ClusterStackSettings;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;

/**
 * The Domains page of a cluster stack (livewire/project/cluster-stack/partials/domains.blade.php):
 * components/resource/sections/ClusterStackDomains.svelte.
 */
class ClusterStackDomainsSection extends Controller implements ResourceSection, SectionRoutes
{
    use RunsClusterStackActions;

    public static function routeNames(): array
    {
        return ['project.cluster-stack.domains'];
    }

    public static function component(): string
    {
        return 'ClusterStackDomains';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeStack $resource */
        return [
            'pollInterval' => 10000,
            'canUpdate' => Gate::allows('update', $resource),
            'dnsLabel' => (string) $resource->dns_label,
            'searchDomain' => $resource->searchDomain(),
            'services' => array_map(
                fn (array $service): array => Arr::only($service, ['service', 'title', 'isDatabase', 'domains', 'domainsHref']),
                ClusterStackData::services($resource, ClusterStackData::workloads($resource)),
            ),
            'urls' => ['dnsLabel' => route('project.cluster-stack.domains.dns-label', $request->route()->parameters(), absolute: false)],
        ];
    }

    public static function routes(string $type): void
    {
        Route::post('/domains/dns-label', [self::class, 'saveDnsLabel'])->name("project.{$type}.domains.dns-label");
    }

    public function saveDnsLabel(Request $request): JsonResponse
    {
        return $this->runOnStack(
            $request,
            fn (NodeStack $stack, User $user): string => ClusterStackSettings::saveDnsLabel($stack, $this->text($request, 'dnsLabel'), $user),
            fn (NodeStack $stack): array => ['dnsLabel' => (string) $stack->dns_label],
        );
    }
}
