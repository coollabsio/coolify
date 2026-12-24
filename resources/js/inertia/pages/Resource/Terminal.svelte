<script lang="ts">
    // livewire/project/shared/execute-container-command.blade.php for an application, a database, or a service: the
    // resource layout (heading, configuration checker, sidebar) and the container terminal.
    import ResourceLayout from '@/components/resource/ResourceLayout.svelte';
    import type { SectionResource } from '@/components/resource/section';
    import type { ResourceLayoutData } from '@/components/resource/types';
    import ContainerTerminal, { type ContainerTerminalProps } from '@/components/terminal/ContainerTerminal.svelte';

    let { resource, layout, terminal }: {
        resource: SectionResource & { type: ResourceLayoutData['type'] };
        layout: ResourceLayoutData;
        terminal: ContainerTerminalProps;
    } = $props();
</script>

<ResourceLayout {layout}>
    <div class="min-w-0">
        {#key resource.uuid}
            <ContainerTerminal type={resource.type} {terminal} />
        {/key}
    </div>
</ResourceLayout>
