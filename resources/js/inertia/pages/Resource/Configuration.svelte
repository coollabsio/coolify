<script lang="ts">
    // livewire/project/{application,database,service}/configuration.blade.php: the resource layout (heading,
    // configuration checker, sidebar) and the section of the route (App\Http\Controllers\Web\Resource\Sections).
    import type { Component } from 'svelte';
    import ResourceLayout from '@/components/resource/ResourceLayout.svelte';
    import TemplateUpdateBanner from '@/components/resource/TemplateUpdateBanner.svelte';
    import type { SectionResource } from '@/components/resource/section';
    import type { ResourceLayoutData } from '@/components/resource/types';

    type SectionComponent = Component<{ resource: SectionResource; sectionProps: never }>;

    let { resource, layout, section, sectionProps }: {
        resource: SectionResource;
        layout: ResourceLayoutData;
        section: { routeName: string; component: string | null };
        sectionProps: Record<string, unknown>;
    } = $props();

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

<ResourceLayout {layout} {statusProps} banner={layout.templateUpdate ? templateBanner : undefined}>
    <div class="min-w-0">
        {#if loaded && loaded.routeName === section.routeName}
            {#key loaded.routeName}
                <loaded.component {resource} sectionProps={sectionProps as never} />
            {/key}
        {/if}
    </div>
</ResourceLayout>

{#snippet templateBanner()}
    {#if layout.templateUpdate}
        <TemplateUpdateBanner banner={layout.templateUpdate} />
    {/if}
{/snippet}
