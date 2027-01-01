<script lang="ts">
    // The frame of every Node page: components/node/navbar.blade.php (top bar context and mobile heading) and
    // components/node/sidebar.blade.php (the server menu in the main sidebar), around the page body.
    //
    //     <NodeLayout {nodeLayout} activeMenu="danger">…</NodeLayout>
    //
    // `nodeLayout` comes from NodePageController for every page of App\Http\Controllers\Web\Cluster\NodePages. Poll
    // with pollProps() of ./poll.svelte, and include 'nodeLayout' where the Blade page polls the full component.
    import type { Snippet } from 'svelte';
    import { teleport } from '@/components/server/api';
    import ExperimentalIcon from '@/components/ui/ExperimentalIcon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { visit } from '@/lib/shell.svelte';
    import PageMenu from './PageMenu.svelte';
    import type { NodeLayoutData } from './types';

    let { nodeLayout: layout, activeMenu, bodyClass = 'flex w-full min-w-0 flex-col gap-6', children }: {
        /** The `nodeLayout` prop of App\Support\NodeLayout::props(). */
        nodeLayout: NodeLayoutData;
        /** The `key` of the menu item of this page (App\Support\NodeLayout::menuItems()). */
        activeMenu: string;
        /** The classes of the column next to the menu, for a Blade page with other classes. */
        bodyClass?: string;
        children: Snippet;
    } = $props();
</script>

<div>
    <div use:teleport={'server-topbar-context'}>
        <div data-testid="node-topbar-context" class="flex min-w-0 items-center gap-1 text-[13px]">
            {#if layout.cluster}
                <span class="shrink-0 px-0.5 text-neutral-300 dark:text-fg-faint">/</span>
                <a href={layout.cluster.href} use:visit
                    class="min-w-0 max-w-48 truncate rounded-md px-2 py-1 text-neutral-600 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-dim dark:hover:bg-white/[0.05] dark:hover:text-fg">{layout.cluster.name}</a>
            {/if}
            <span class="shrink-0 px-0.5 text-neutral-300 dark:text-fg-faint">/</span>
            <span class="min-w-0 truncate px-2 font-semibold text-black dark:text-fg">{layout.name}</span>
            <ExperimentalIcon class="shrink-0" />
            <StatusBadge status={layout.status.status} type={layout.status.type} />
        </div>
    </div>

    <div class="mb-3 w-full lg:hidden">
        <div class="flex min-w-0 flex-col gap-2">
            {#if layout.cluster}
                <a href={layout.cluster.href} use:visit
                    class="self-start text-[12px] text-neutral-500 hover:text-black dark:text-fg-dim dark:hover:text-fg">{layout.cluster.name}</a>
            {/if}
            <h1 class="min-w-0 truncate text-[24px]! leading-7! font-semibold! tracking-tight! text-black dark:text-fg">{layout.name}</h1>
            <StatusBadge class="self-start" status={layout.status.status} type={layout.status.type} />
        </div>
    </div>

    <div class="node-settings-workspace application-settings-workspace mt-4 grid w-full max-w-none min-w-0 gap-8 lg:mt-0 xl:grid-cols-[210px_minmax(0,1fr)] xl:gap-8">
        <PageMenu {layout} {activeMenu} label="Server configuration sections" starredMenu="node" />
        <div class={bodyClass}>
            {@render children()}
        </div>
    </div>
</div>
