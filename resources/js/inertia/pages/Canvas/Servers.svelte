<script lang="ts" module>
    // Full-bleed shell (AppLayout fullBleed) from the first render, so the canvas mounts once.
    export const layout = { fullBleed: true };
</script>

<script lang="ts">
    // livewire/server/canvas.blade.php (Livewire\Server\Canvas): all servers with their resources, or one server with its
    // navbar and menu (ServerLayout in canvas mode).
    import AppLink from '@/components/ui/AppLink.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import CanvasHost from '@/components/canvas/CanvasHost.svelte';
    import CanvasListLink from '@/components/canvas/CanvasListLink.svelte';
    import ServerLayout, { type ServerLayoutData } from '@/components/server/ServerLayout.svelte';

    let { canvas, serverLayout, listUrl, newServerUrl }: {
        canvas: Record<string, string>;
        serverLayout: ServerLayoutData | null;
        listUrl: string;
        newServerUrl: string | null;
    } = $props();
</script>

{#snippet host()}
    {#key canvas.endpoint}
        <CanvasHost dataset={canvas} class="relative min-h-0 flex-1">
            {#if serverLayout}
                <CanvasListLink data-ec-views {listUrl} view="list" />
            {:else}
                <div data-ec-views class="flex items-center gap-2">
                    <CanvasListLink {listUrl} />
                    {#if newServerUrl}
                        <AppLink href={newServerUrl} class="button button-highlighted whitespace-nowrap">
                            <Reicon name="plus" class="size-3.5" />
                            New server
                        </AppLink>
                    {/if}
                </div>
            {/if}
        </CanvasHost>
    {/key}
{/snippet}

{#if serverLayout}
    <ServerLayout {serverLayout} activeMenu="resources" canvas>
        {@render host()}
    </ServerLayout>
{:else}
    <div class="flex h-full flex-col">
        {@render host()}
    </div>
{/if}
