<script lang="ts" module>
    // Full-bleed shell (AppLayout fullBleed) from the first render, so the canvas mounts once.
    export const layout = { fullBleed: true };
</script>

<script lang="ts">
    // livewire/project/projects-canvas.blade.php (Livewire\Project\ProjectsCanvas): every project of the team. The
    // toolbar button opens the "New Project" modal (Livewire project.add-empty).
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import CanvasHost from '@/components/canvas/CanvasHost.svelte';
    import CanvasListLink from '@/components/canvas/CanvasListLink.svelte';
    import CreateProjectForm from '@/components/projects/CreateProjectForm.svelte';

    let { canvas, listUrl, storeProjectUrl }: { canvas: Record<string, string>; listUrl: string; storeProjectUrl: string | null } = $props();

    let newProjectOpen = $state(false);
</script>

<div class="h-full">
    <CanvasHost dataset={canvas} class="relative h-full">
        <div data-ec-views class="flex items-center gap-2">
            <CanvasListLink {listUrl} />
            {#if storeProjectUrl}
                <button type="button" onclick={() => (newProjectOpen = true)}
                    class="button button-highlighted whitespace-nowrap">
                    <Reicon name="plus" class="size-3.5" />
                    New project
                </button>
            {/if}
        </div>
    </CanvasHost>
    {#if storeProjectUrl}
        <ModalInput title="New Project" bind:open={newProjectOpen}>
            {#snippet content()}{/snippet}
            <CreateProjectForm url={storeProjectUrl} />
        </ModalInput>
    {/if}
</div>
