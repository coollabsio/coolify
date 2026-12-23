<script lang="ts" module>
    // Full-bleed shell (AppLayout fullBleed) from the first render, so the canvas mounts once.
    export const layout = { fullBleed: true };
</script>

<script lang="ts">
    // livewire/shared-variables/canvas.blade.php (Livewire\SharedVariables\Canvas): the shared variables of one scope and
    // the resources that use them. The toolbar button opens the "New Shared Variable" modal.
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import AddSharedVariableForm from '@/components/canvas/AddSharedVariableForm.svelte';
    import CanvasHost from '@/components/canvas/CanvasHost.svelte';
    import CanvasListLink from '@/components/canvas/CanvasListLink.svelte';

    let { canvas, listUrl, storeVariableUrl, searchItems }: {
        canvas: Record<string, string>;
        listUrl: string;
        canvasUrl: string;
        storeVariableUrl: string | null;
        /** The page search items of components/shared-variables/sidebar.blade.php. */
        searchItems: unknown[];
    } = $props();

    let addOpen = $state(false);
</script>

<div class="flex h-full flex-col">
    <div hidden data-settings-search-items={JSON.stringify(searchItems)}></div>
    {#key canvas.endpoint}
        <CanvasHost dataset={canvas} class="relative min-h-0 flex-1">
            <div data-ec-views class="flex items-center gap-2">
                <CanvasListLink {listUrl} view="list" />
                {#if storeVariableUrl}
                    <button type="button" onclick={() => (addOpen = true)}
                        class="button button-highlighted whitespace-nowrap">
                        <Reicon name="plus" class="size-3.5" />
                        Add variable
                    </button>
                {/if}
            </div>
        </CanvasHost>
    {/key}
    {#if storeVariableUrl}
        <ModalInput title="New Shared Variable" bind:open={addOpen}>
            {#snippet content()}{/snippet}
            <AddSharedVariableForm url={storeVariableUrl} onsubmitted={() => (addOpen = false)} />
        </ModalInput>
    {/if}
</div>
