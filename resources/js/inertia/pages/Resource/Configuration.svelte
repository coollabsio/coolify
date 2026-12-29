<script lang="ts">
    // livewire/project/{application,database,service}/configuration.blade.php: the resource layout (heading,
    // configuration checker, sidebar) and the section of the route (App\Http\Controllers\Web\Resource\Sections).
    // livewire/project/{cluster-application,cluster-stack}/show.blade.php: the same with ClusterResourceLayout.
    import { untrack, type Component } from 'svelte';
    import ClusterResourceLayout from '@/components/resource/ClusterResourceLayout.svelte';
    import type { ClusterLayoutData, ClusterLive } from '@/components/resource/clusterTypes';
    import ResourceLayout from '@/components/resource/ResourceLayout.svelte';
    import TemplateUpdateBanner from '@/components/resource/TemplateUpdateBanner.svelte';
    import type { SectionRefresh, SectionResource } from '@/components/resource/section';
    import { requestJson } from '@/lib/http';
    import type { ResourceLayoutData } from '@/components/resource/types';

    type SectionComponent = Component<{ resource: SectionResource; sectionProps: never; refresh: SectionRefresh }>;

    let { resource, layout, section, sectionProps }: {
        resource: SectionResource;
        layout: ResourceLayoutData | ClusterLayoutData;
        section: { routeName: string; component: string | null };
        sectionProps: Record<string, unknown> & { pollInterval?: number | null };
    } = $props();

    function isCluster(data: ResourceLayoutData | ClusterLayoutData): data is ClusterLayoutData {
        return data.type === 'cluster-application' || data.type === 'cluster-stack';
    }

    // The poll of a cluster page (pollInterval, see Sections\ResourceSection). The result replaces `sectionProps` until the
    // next page visit or partial reload.
    let polled = $state.raw<{ base: typeof sectionProps; props: typeof sectionProps } | null>(null);
    let polledLive = $state.raw<ClusterLive | null>(null);
    const currentProps = $derived(polled?.base === sectionProps ? polled.props : sectionProps);
    const pollInterval = $derived(currentProps.pollInterval ?? null);

    // The view state that a section sent with refresh() (search, page): each poll sends it instead of the query of the URL.
    let viewQuery: string | null = null;
    let viewPathname = '';
    let visit = $state(0);
    let lastRequest = 0;
    let polling = false;

    const refresh: SectionRefresh = async ({ pathname, query } = {}) => {
        if (!isCluster(layout)) {
            return false;
        }
        if (query !== undefined) {
            viewQuery = query;
            viewPathname = window.location.pathname;
        }
        const request = ++lastRequest;
        const base = untrack(() => sectionProps);
        const path = (pathname ?? window.location.pathname) + (viewQuery ?? window.location.search);
        polling = true;
        const body = await requestJson<{ sectionProps: typeof sectionProps; live: ClusterLive }>(`${layout.urls.section}?${new URLSearchParams({ path })}`);
        if (request === lastRequest) {
            polling = false;
        }
        // Drop the answer when a newer request started, or the page or its props changed while it ran.
        if (!body || request !== lastRequest || base !== untrack(() => sectionProps)) {
            return false;
        }
        if (pathname !== undefined) {
            window.history.replaceState(window.history.state, '', pathname);
            viewPathname = pathname;
        }
        polledLive = body.live;
        // Equal props keep their identity, so a section does not reset a form on each poll.
        if (JSON.stringify(body.sectionProps) !== JSON.stringify(untrack(() => currentProps))) {
            polled = { base, props: body.sectionProps };
        }
        return true;
    };

    $effect(() => {
        if (!pollInterval || !isCluster(layout)) {
            return;
        }
        const timer = setInterval(() => {
            if (!polling && document.visibilityState === 'visible') {
                refresh();
            }
        }, pollInterval);
        return () => clearInterval(timer);
    });

    // New props of the server have the default view: ask for the view of the section again, or drop it after a visit.
    $effect(() => {
        void sectionProps;
        untrack(() => {
            if (viewQuery === null) {
                return;
            }
            if (window.location.pathname === viewPathname) {
                refresh();
            } else {
                viewQuery = null;
                visit++;
            }
        });
    });

    // Each section is its own chunk: a section that does not compile breaks only its own route.
    const modules = import.meta.glob<{ default: SectionComponent }>('@/components/resource/sections/*.svelte');

    function loader(name: string): (() => Promise<{ default: SectionComponent }>) | undefined {
        const key = Object.keys(modules).find((path) => path.endsWith(`/sections/${name}.svelte`));
        return key ? modules[key] : undefined;
    }

    // The sections that show the state of the containers.
    const statusProps = $derived(['DatabaseGeneral', 'Servers', 'ServiceConfiguration'].includes(section.component ?? '') ? ['sectionProps'] : []);

    // The component of the current route. It renders only with the props of its own route.
    let loaded = $state<{ routeName: string; component: SectionComponent } | null>(null);

    $effect(() => {
        const { routeName, component: name } = section;
        const load = name ? loader(name) : undefined;
        if (!load) {
            loaded = null;
            return;
        }
        let cancelled = false;
        load().then((module) => {
            if (!cancelled) {
                loaded = { routeName, component: module.default };
            }
        });
        return () => {
            cancelled = true;
        };
    });
</script>

{#snippet sectionContent()}
    {#if loaded && loaded.routeName === section.routeName}
        {#key `${loaded.routeName}#${visit}`}
            <loaded.component {resource} sectionProps={currentProps as never} {refresh} />
        {/key}
    {/if}
{/snippet}

{#if isCluster(layout)}
    <!-- The teleported menus go into other slots for another resource (a stack, a service of it). -->
    {#key layout.uuid}
        <ClusterResourceLayout {layout} {polledLive}>
            {@render sectionContent()}
        </ClusterResourceLayout>
    {/key}
{:else}
    <ResourceLayout {layout} {statusProps} banner={layout.templateUpdate ? templateBanner : undefined}>
        <div class="min-w-0">
            {@render sectionContent()}
        </div>
    </ResourceLayout>
{/if}

{#snippet templateBanner()}
    {#if !isCluster(layout) && layout.templateUpdate}
        <TemplateUpdateBanner banner={layout.templateUpdate} />
    {/if}
{/snippet}
