<script lang="ts">
    // livewire/project/shared/execute-container-command.blade.php for a server: the server layout and its terminal.
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import ContainerTerminal, { type ContainerTerminalProps } from '@/components/terminal/ContainerTerminal.svelte';

    let { serverLayout, terminal }: { serverLayout: ServerLayoutData; terminal: ContainerTerminalProps } = $props();
</script>

<ServerLayout {serverLayout} activeMenu="terminal">
    <div class="min-w-0">
        {#key serverLayout.uuid}
            <ContainerTerminal type="server" {terminal} />
        {/key}
    </div>
</ServerLayout>
