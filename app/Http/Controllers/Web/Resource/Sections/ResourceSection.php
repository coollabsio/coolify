<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\Request;

/**
 * One section of the configuration pages of applications, databases, services, and cluster resources in the Svelte UI: the part of
 * livewire/project/{application,database,service}/configuration.blade.php that one route name renders (for example
 * `project.application.tags` renders `livewire:project.shared.tags`).
 *
 * How a section is found and rendered
 * - Put the class in app/Http/Controllers/Web/Resource/Sections/. ResourceSections finds every class there that
 *   implements this interface (no registration). One class can serve the routes of several resource types.
 * - ResourceConfigurationController resolves the resource exactly like the Livewire mount() (team scope, policies,
 *   redirects, and the conditions of the Blade @if, such as Swarm-only or git-only sections), builds the layout
 *   (heading, configuration checker, sidebar), and then calls props() of the section of the current route name.
 *   A route name without a section answers with a redirect to the same URL with ?ui=livewire.
 * - pages/Resource/Configuration.svelte renders resources/js/inertia/components/resource/sections/{component()}.svelte
 *   with the props `sectionProps` (the array of props()) and `resource` (type, uuid, name, team id, route parameters,
 *   see ResourceConfigurationController::resourceProp()).
 *
 * Mutations (save, add, delete)
 * - Implement SectionRoutes as well, and register the routes in its routes(): ResourceSections calls it inside the
 *   route group of each resource type, so the URIs are relative to the resource
 *   (project/{project_uuid}/environment/{environment_uuid}/{application|database|service}/{…_uuid}).
 *   Use POST (or DELETE/PATCH) and names like `project.application.tags.add`. SwitchToResourceTeam switches teams only
 *   on GET, so mutations may live there. A GET endpoint that the page polls must NOT live there (SwitchToResourceTeam
 *   would switch the session team on each poll): register it outside the resource prefix, with its own uuid param.
 * - In the endpoint: $resolved = ConfigurationResource::fromRequest($request) (team-scoped lookup, 404 otherwise),
 *   then $this->authorize('update' | 'deploy' | ..., $resolved->resource) with the same ability as the Livewire method,
 *   validate every input with types and the same rules and messages as Livewire, and validate submitted ids of related
 *   records against $resolved->resource->team(). Move the logic into an Action that the Livewire component calls too.
 * - Answer JSON: SectionResponse::toasts([...]) => {toasts: [{type, title, description}]} (descriptions are HTML: escape
 *   dynamic text with e()), or 422 {errors: {field: [message]}} for validation. The client (components/resource/section.ts
 *   sectionRequest()) shows the toasts and reloads only `sectionProps` (Inertia partial reload). A confirmation dialog
 *   (ModalConfirmation) uses lib/confirmation.ts submitConfirmation(url, payload, {only: ['sectionProps']}) with JSON
 *   {toast?, redirect?}.
 * - The layout (heading status) reloads with the prop `layout`; a section that changes it (for example a domain change)
 *   reloads ['sectionProps', 'layout'].
 *
 * Cluster types: 'cluster-application' (NodeWorkload: an application, a database, or a service of a stack) and
 * 'cluster-stack' (NodeStack)
 * - Everything above applies. The frame (ClusterResourceLayout, components/resource/ClusterResourceLayout.svelte) is the
 *   part of livewire/project/{cluster-application,cluster-stack}/show.blade.php around the @if of the section: heading,
 *   actions, sidebars, and the callouts above the section. A section renders only what its @if branch renders. The URLs
 *   exist already in routes/web.php (Route::ui): a page switches from Livewire to Svelte as soon as a class names its
 *   route. ClusterResourceLayout::abortUnlessPageExists() has the 404 rules of the Livewire mount().
 * - Add a section: Sections/Cluster<Name>Section.php with routeNames() ['project.cluster-application.<page>'] and
 *   component() 'Cluster<Name>', and sections/Cluster<Name>.svelte. If the Livewire page embeds a component that the v4
 *   pages embed too, add the cluster route name to the section class of that component instead (TagsSection,
 *   WebhooksSection), and branch on the model only where the Livewire component does.
 * - Share a section between both types: name the routes of both in routeNames(). ResourceSections::routes($type) calls
 *   routes() for a cluster type only when routeNames() has a page of that type, so use "project.{$type}.…" as the
 *   route name, never a fixed type. The parameters are workload_uuid and stack_uuid; build URLs with
 *   route("project.{$type}.…", $request->route()->parameters()) as TagsSection does.
 * - The General page of an application and of a database have one route name: use 'project.cluster-application.show' for
 *   the application, and 'project.cluster-application.show@database' (ResourceSections::DATABASE_SUFFIX) for the database.
 * - Poll: return 'pollInterval' => <milliseconds> in props(), with the interval of the wire:poll in show.blade.php or
 *   in the partial, and null while the Livewire page does not poll (for example 2000 while a deployment runs, else
 *   null). pages/Resource/Configuration.svelte then calls props() again with that interval while the tab is visible
 *   (ResourceLayoutController::section(), outside the project prefix, so it does not switch the session team) and
 *   replaces `sectionProps` only when they changed. The status in the heading refreshes with it, and every 10 s without
 *   it. Rules for a polled section: read the query and the route parameters from $request, not from request() (the
 *   poll has another URL); return no value that changes on each call, for example a relative time (send the timestamp
 *   text of Livewire, or format it in the browser); keep unsaved form edits in the component when new props arrive.
 *   The cluster types only: a section of a v4 resource with 'pollInterval' does not poll.
 * - Compare with scripts/ui-parity: the prefixes capp-, cdb-, and cstack- in e2e/visual/cluster-routes.ts.
 *
 * Secrets: props() must not return values that the Livewire section hides from this user (same redaction rules).
 */
interface ResourceSection
{
    /**
     * The route names that this section renders, for example ['project.application.tags', 'project.database.tags'].
     *
     * @return list<string>
     */
    public static function routeNames(): array;

    /**
     * The Svelte component under resources/js/inertia/components/resource/sections/, without .svelte (for example 'Tags').
     */
    public static function component(): string;

    /**
     * The props of the section component (`sectionProps`). $resource is the Application, Service, standalone
     * database, NodeWorkload, or NodeStack of the page, with environment.project loaded. Check per-field abilities here (Gate::allows('update', $resource)).
     *
     * @return array<string, mixed>
     */
    public static function props(Model $resource, Request $request): array;
}
