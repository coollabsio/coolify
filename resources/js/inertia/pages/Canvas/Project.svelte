<script lang="ts" module>
    // Full-bleed shell (AppLayout fullBleed) from the first render, so the canvas mounts once.
    export const layout = { fullBleed: true };
</script>

<script lang="ts">
    // livewire/project/project-canvas.blade.php (Livewire\Project\ProjectCanvas): every environment of a project. The
    // toolbar button opens the "New Environment" modal (Livewire\Concerns\CreatesEnvironments).
    import AppLink from '@/components/ui/AppLink.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import CanvasHost from '@/components/canvas/CanvasHost.svelte';
    import CanvasListLink from '@/components/canvas/CanvasListLink.svelte';
    import NewEnvironmentForm from '@/components/project-show/NewEnvironmentForm.svelte';

    let { canvas, projectName, urls }: {
        canvas: Record<string, string>;
        projectName: string;
        urls: { list: string; settings: string | null; storeEnvironment: string | null };
    } = $props();

    let newEnvironmentOpen = $state(false);
</script>

<div class="h-full">
    {#key canvas.endpoint}
        <CanvasHost dataset={canvas} class="relative h-full">
            <div data-ec-views class="flex items-center gap-2">
                <CanvasListLink listUrl={urls.list} />
                {#if urls.settings && urls.storeEnvironment}
                    <AppLink href={urls.settings} class="button whitespace-nowrap" title="Project settings"
                        aria-label="Open settings for {projectName}">
                        <Reicon name="settings" class="size-3.5" />
                        Settings
                    </AppLink>
                    <button type="button" onclick={() => (newEnvironmentOpen = true)}
                        class="button button-highlighted whitespace-nowrap">
                        <Reicon name="plus" class="size-3.5" />
                        New environment
                    </button>
                {/if}
            </div>
        </CanvasHost>
    {/key}
    {#if urls.storeEnvironment}
        <ModalInput title="New Environment" bind:open={newEnvironmentOpen}>
            {#snippet content()}{/snippet}
            <NewEnvironmentForm url={urls.storeEnvironment} />
        </ModalInput>
    {/if}
</div>
