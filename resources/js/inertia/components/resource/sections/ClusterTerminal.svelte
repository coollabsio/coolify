<script lang="ts">
    // livewire/project/cluster-{application,stack}/partials/terminal.blade.php (Sections\ClusterTerminalSection): the
    // terminal of the containers of a cluster application, cluster database, or cluster stack.
    import ContainerTerminal, { type ContainerTerminalProps } from '@/components/terminal/ContainerTerminal.svelte';
    import type { SectionResource } from '../section';

    let { resource, sectionProps }: {
        resource: SectionResource & { type: 'cluster-application' | 'cluster-stack' };
        sectionProps: { terminal: ContainerTerminalProps };
    } = $props();
</script>

<div>
    <ContainerTerminal type={resource.type} terminal={sectionProps.terminal} />
</div>
