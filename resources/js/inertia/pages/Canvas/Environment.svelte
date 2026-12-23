<script lang="ts" module>
    // Full-bleed shell (AppLayout fullBleed) from the first render, so the canvas mounts once.
    export const layout = { fullBleed: true };
</script>

<script lang="ts">
    // livewire/project/environment-canvas.blade.php (Livewire\Project\EnvironmentCanvas): the canvas of one environment's
    // resources. The canvas (resources/js/canvas/environment) moves the [data-ec-views] group into its toolbar.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import CanvasHost from '@/components/canvas/CanvasHost.svelte';
    import CanvasListLink from '@/components/canvas/CanvasListLink.svelte';

    let { canvas, environmentName, urls }: {
        canvas: Record<string, string>;
        environmentName: string;
        urls: { list: string; canvas: string; sharedVariables: string; settings: string | null; newResource: string | null };
    } = $props();
</script>

<div class="h-full">
    {#key canvas.environment}
        <CanvasHost dataset={canvas} class="relative h-full">
            <div data-ec-views class="flex items-center gap-2">
                <CanvasListLink listUrl={urls.list} />
                <AppLink href={urls.sharedVariables} class="button whitespace-nowrap" title="Shared variables for this environment"
                    aria-label="Shared variables for {environmentName}">
                    <Reicon name="variables" class="size-3.5" />
                    Shared variables
                </AppLink>
                {#if urls.settings}
                    <AppLink href={urls.settings} class="button whitespace-nowrap" title="Environment settings"
                        aria-label="Open settings for {environmentName}">
                        <Reicon name="settings" class="size-3.5" />
                        Settings
                    </AppLink>
                {/if}
                {#if urls.newResource}
                    <AppLink href={urls.newResource} class="button button-highlighted whitespace-nowrap">
                        <Reicon name="plus" class="size-3.5" />
                        New resource
                    </AppLink>
                {/if}
            </div>
        </CanvasHost>
    {/key}
</div>
