<script lang="ts">
    // components/shared-variables/view-controls.blade.php: the search input and the list / grid switch of the
    // projects, environments, and servers pages. Only the view that is not current shows, as an icon button.
    import Reicon from '@/components/ui/Reicon.svelte';
    import type { ListViewMode } from './search';

    let { label, search = $bindable(''), viewMode = $bindable('grid'), storageKey }: {
        label: string;
        search?: string;
        viewMode?: ListViewMode;
        /** The localStorage key of the view (the Blade page reads the same one). */
        storageKey: string;
    } = $props();

    const views: [ListViewMode, string, string][] = [
        ['list', 'List view', 'unordered-list'],
        ['grid', 'Grid view', 'grid'],
    ];

    function setView(mode: ListViewMode): void {
        viewMode = mode;
        localStorage.setItem(storageKey, mode);
    }
</script>

<div class="mb-4 flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
    <div class="relative w-full sm:max-w-sm">
        <Reicon name="search"
            class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
        <input bind:value={search} type="search" placeholder="Search {label.toLowerCase()}"
            class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
        {#if search}
            <button onclick={() => (search = '')} type="button"
                class="absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
                aria-label="Clear search">
                <Reicon name="x" class="size-3" />
            </button>
        {/if}
    </div>

    <div class="view-toggle w-fit">
        {#each views as [mode, viewLabel, icon] (mode)}
            {#if viewMode !== mode}
                <button type="button" onclick={() => setView(mode)}
                    title={viewLabel} aria-label={viewLabel}
                    class="relative flex h-7.5 w-7.5 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:hover:text-white">
                    <Reicon name={icon} class="size-3.5" />
                </button>
            {/if}
        {/each}
    </div>
</div>
