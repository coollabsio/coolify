<script lang="ts">
    // livewire/project/shared/execute-container-command.blade.php for a Node: the Node layout and its terminal.
    import NodeLayout from '@/components/cluster/NodeLayout.svelte';
    import type { NodeLayoutData } from '@/components/cluster/types';
    import ContainerTerminal, { type ContainerTerminalProps } from '@/components/terminal/ContainerTerminal.svelte';

    let { nodeLayout, terminal }: { nodeLayout: NodeLayoutData; terminal: ContainerTerminalProps } = $props();
</script>

<NodeLayout {nodeLayout} activeMenu="terminal" bodyClass="min-w-0">
    {#key nodeLayout.uuid}
        <ContainerTerminal type="node" {terminal} />
    {/key}
</NodeLayout>
