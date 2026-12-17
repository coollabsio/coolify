<script lang="ts">
    // components/canvas-view-toggle.blade.php with `on-canvas`: on a canvas page only the way back, one "List view" link
    // to the list (?view= makes the list the remembered view again, see RemembersCanvasView).
    import type { HTMLAttributes } from 'svelte/elements';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';

    let { listUrl, view = 'table', class: className = '', ...rest }: HTMLAttributes<HTMLDivElement> & {
        listUrl: string;
        /** The first view of the list page: `table` (table / grid pages) or `list` (pages with one list view). */
        view?: 'table' | 'list';
        class?: string;
    } = $props();
</script>

<div {...rest} class={['view-toggle', className]}>
    <AppLink href="{listUrl}?view={view}"
        class="relative flex h-7.5 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2.5 text-[12px] font-medium transition-colors text-neutral-400 hover:bg-neutral-100 hover:text-black dark:hover:text-white"
        title="List view">
        <Reicon name="unordered-list" class="size-3.5" />
        List view
    </AppLink>
</div>
