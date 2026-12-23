<script lang="ts" module>
    // Full-bleed shell (AppLayout fullBleed) from the first render, so the canvas mounts once.
    export const layout = { fullBleed: true };
</script>

<script lang="ts">
    // livewire/tags/canvas.blade.php (Livewire\Tags\Canvas): the team's tags and the resources that have them. The
    // toolbar button opens the "New tag" modal (Livewire\Concerns\CreatesTags).
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import CanvasHost from '@/components/canvas/CanvasHost.svelte';
    import CanvasListLink from '@/components/canvas/CanvasListLink.svelte';
    import NewTagForm from '@/components/canvas/NewTagForm.svelte';

    let { canvas, listUrl, storeTagUrl }: { canvas: Record<string, string>; listUrl: string; storeTagUrl: string | null } = $props();

    let newTagOpen = $state(false);
</script>

<div class="h-full">
    <CanvasHost dataset={canvas} class="relative h-full">
        <div data-ec-views class="flex items-center gap-2">
            <CanvasListLink {listUrl} />
            {#if storeTagUrl}
                <button type="button" onclick={() => (newTagOpen = true)}
                    class="button button-highlighted whitespace-nowrap">
                    <Reicon name="plus" class="size-3.5" />
                    New tag
                </button>
            {/if}
        </div>
    </CanvasHost>
    {#if storeTagUrl}
        <ModalInput title="New tag" bind:open={newTagOpen}>
            {#snippet content()}{/snippet}
            <NewTagForm url={storeTagUrl} />
        </ModalInput>
    {/if}
</div>
