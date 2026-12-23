<script lang="ts">
    // components/canvas-view-toggle.blade.php on a list page with a table and a grid view: an icon button that
    // switches to the view that is not current, and a link to the canvas.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';

    type ViewMode = 'table' | 'grid';

    let { viewMode, canvasUrl = null, showViews = true, onchange }: {
        viewMode: ViewMode;
        canvasUrl?: string | null;
        /** False: only the canvas link (Blade :views="[]"). */
        showViews?: boolean;
        onchange: (mode: ViewMode) => void;
    } = $props();

    const views: [ViewMode, string, string][] = [
        ['table', 'Table view', 'unordered-list'],
        ['grid', 'Grid view', 'grid'],
    ];
    const canvasItem = 'relative flex h-7.5 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2.5 text-[12px] font-medium transition-colors';
    const idle = 'text-neutral-400 hover:bg-neutral-100 hover:text-black dark:hover:text-white';
</script>

<div class="view-toggle">
    {#if showViews}
    <span class="flex w-7.5 shrink-0">
        {#each views as [mode, label, icon] (mode)}
            <button type="button" onclick={() => onchange(mode)} style:display={viewMode !== mode ? null : 'none'}
                class="{canvasItem} {idle} w-7.5 justify-center px-0!"
                title={label} aria-label={label}>
                <Reicon name={icon} class="size-3.5" />
            </button>
        {/each}
    </span>
    {/if}
    {#if canvasUrl}
        <AppLink href={canvasUrl}
            class="{canvasItem} {idle}" title="Canvas view (experimental): see everything and how it connects">
            <Reicon name="deploy-canvas" class="size-3.5" />
            Canvas
            <span
                class="ml-0.5 inline-flex items-center rounded-full bg-coollabs px-1.5 py-px text-[10px] leading-4 font-semibold text-white">
                Try it
            </span>
        </AppLink>
    {/if}
</div>
