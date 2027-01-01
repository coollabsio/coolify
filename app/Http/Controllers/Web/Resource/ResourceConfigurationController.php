<?php

namespace App\Http\Controllers\Web\Resource;

use App\Http\Controllers\Controller;
use App\Models\Application;
use App\Models\Service;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Routing\Route;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the configuration pages of applications, databases, and services
 * (Livewire Project\{Application,Database,Service}\Configuration), and of the cluster application and cluster stack pages
 * (Livewire Project\{ClusterApplication,ClusterStack}\Show). Every route of those components points here.
 *
 * It resolves the resource like the Livewire mount(), builds the layout (ResourceLayout: heading, configuration
 * checker, sidebar), and renders pages/Resource/Configuration.svelte with the section of the route name
 * (Sections/*, see the contract in Sections\ResourceSection). A route without a section opens the Livewire version.
 */
class ResourceConfigurationController extends Controller
{
    public function show(Request $request): Response|RedirectResponse
    {
        $routeName = (string) $request->route()?->getName();
        if (! ResourceSections::has($routeName)) {
            return redirect()->to($this->livewireUrl($request));
        }

        $resolved = $this->resolve($request);
        if ($resolved instanceof RedirectResponse) {
            return $resolved;
        }
        $resource = $resolved->resource;
        $sectionClass = ResourceSections::forRoute($routeName, $resource);
        if ($sectionClass === null) {
            // Only the General page of a cluster application or of a cluster database can miss here.
            return redirect()->to($this->livewireUrl($request));
        }

        // The @if conditions of the configuration views: the section renders nothing when they fail.
        $available = $this->sectionAvailable($resolved, $routeName);

        return Inertia::render('Resource/Configuration', [
            'title' => $resolved->isCluster()
                ? ClusterResourceLayout::title($resolved, $routeName)
                : Str::limit((string) $resource->name, 10).' > Configuration | Coolify',
            'resource' => $this->resourceProp($resolved),
            'layout' => fn () => ResourceLayout::props($resolved, $request, $routeName),
            'navContext' => $resolved->isCluster()
                ? ClusterResourceLayout::navContext($resolved)
                : [['depth' => 0, 'label' => 'Dashboard', 'backTitle' => 'Back to the main menu', 'name' => $resource->name]],
            'breadcrumbs' => fn () => ResourceLayout::breadcrumbs($resolved),
            'section' => [
                'routeName' => $routeName,
                'component' => $available ? $sectionClass::component() : null,
            ],
            'sectionProps' => fn () => $available ? $sectionClass::props($resource, $request) : [],
        ]);
    }

    /**
     * UiStack::svelteUris(): only the routes with a section open as Svelte pages; links to the others load in full.
     */
    public static function hasSvelteVersion(Route $route): bool
    {
        return ResourceSections::has($route->getName());
    }

    /**
     * The `resource` prop: what every section gets besides its own props.
     *
     * @return array{type: string, uuid: string, name: string, teamId: int|null, routeParameters: array<string, string>, canUpdate: bool, canDeploy: bool}
     */
    public static function resourceProp(ConfigurationResource $resolved): array
    {
        $resource = $resolved->resource;

        return [
            'type' => $resolved->type,
            'uuid' => $resource->uuid,
            'name' => (string) $resource->name,
            'teamId' => $resolved->project->team_id,
            'routeParameters' => $resolved->routeParameters(),
            'canUpdate' => Gate::allows('update', $resource),
            'canDeploy' => Gate::allows('deploy', $resource),
        ];
    }

    /**
     * The mount() of the Livewire configuration component of the route.
     */
    private function resolve(Request $request): ConfigurationResource|RedirectResponse
    {
        $type = (string) Str::of((string) $request->route()?->getName())->after('project.')->before('.');

        if ($type === 'database') {
            // Livewire Database\Configuration: a missing database or a denied view goes to the dashboard.
            try {
                $resolved = ConfigurationResource::fromRequest($request);
                $this->authorize('view', $resolved->resource);
            } catch (AuthorizationException) {
                return redirect()->route('dashboard');
            } catch (ModelNotFoundException $e) {
                if ($e->getModel() === Model::class) {
                    return redirect()->route('dashboard');
                }
                throw $e;
            }
            $database = $resolved->resource;
            if (str($database->status)->startsWith('running') && is_null($database->config_hash)) {
                $database->isConfigurationChanged(true);
            }

            return $resolved;
        }

        $resolved = ConfigurationResource::fromRequest($request);
        if ($resolved->isCluster()) {
            $this->authorize('view', $resolved->resource);
            ClusterResourceLayout::abortUnlessPageExists($resolved, $request, (string) $request->route()?->getName());

            return $resolved;
        }

        if ($resolved->resource instanceof Service) {
            $this->authorize('view', $resolved->resource);
            // Service\Heading::mount(): a running service without a configuration hash gets one.
            $service = $resolved->resource;
            if (str($service->status)->contains('running') && is_null($service->config_hash)) {
                $service->isConfigurationChanged(true);
            }
        }

        // Configuration::mount(): an archive site has no environment variables, storages, backups, tasks, or webhooks.
        $routeName = (string) $request->route()?->getName();
        if ($resolved->resource instanceof Application
            && (! $resolved->resource->hasConfigurationPage($routeName)
                || ($resolved->resource->build_pack === 'dockercompose' && $routeName === 'project.application.healthcheck'))) {
            return redirect()->route('project.application.configuration', $resolved->routeParameters());
        }

        return $resolved;
    }

    private function sectionAvailable(ConfigurationResource $resolved, string $routeName): bool
    {
        $resource = $resolved->resource;

        return match ($routeName) {
            'project.application.swarm' => (bool) $resource->destination?->server?->isSwarm(),
            'project.application.source' => $resource->git_based(),
            'project.application.healthcheck' => $resource->build_pack !== 'dockercompose',
            default => true,
        };
    }

    /**
     * The URL of this page with ?ui=livewire: a section without a Svelte version keeps working.
     */
    private function livewireUrl(Request $request): string
    {
        return $request->url().'?'.http_build_query([...$request->query(), 'ui' => 'livewire']);
    }
}
