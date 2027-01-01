<script lang="ts">
    // The frame of every cluster page: livewire/node-cluster/show.blade.php with components/node-cluster/navbar and
    // sidebar. While the network reconciles, or while the page asks for it, it polls the layout and the page data.
    import type { Snippet } from 'svelte';
    import { teleport } from '@/components/server/api';
    import ExperimentalIcon from '@/components/ui/ExperimentalIcon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import PageMenu from './PageMenu.svelte';
    import { pollProps } from './poll.svelte';
    import type { ClusterLayoutData } from './types';

    let { clusterLayout: layout, activeMenu, polling = false, children }: {
        /** The `clusterLayout` prop of App\Support\ClusterLayout::props(). */
        clusterLayout: ClusterLayoutData;
        /** The `key` of the menu item of this page. */
        activeMenu: string;
        /** The page has its own work in progress (the wire:poll of a section). */
        polling?: boolean;
        children: Snippet;
    } = $props();

    // A network sync runs in a queued job, so poll on every tab until it ends. `form` is not reloaded: a poll must
    // not overwrite fields that the user edits.
    pollProps(() => layout.network.isReconciling || polling, ['clusterLayout', 'data']);
</script>

<div>
    <div use:teleport={'server-topbar-context'}>
        <div data-testid="node-cluster-topbar-context" class="flex min-w-0 items-center gap-1 text-[13px]">
            <span class="shrink-0 px-0.5 text-neutral-300 dark:text-fg-faint">/</span>
            <span class="min-w-0 truncate px-2 font-semibold text-black dark:text-fg">{layout.name}</span>
            <ExperimentalIcon class="shrink-0" />
            {#if layout.network.showsBadge}
                <StatusBadge status={layout.network.label} type={layout.network.type} />
            {/if}
        </div>
    </div>

    <div class="mb-3 w-full lg:hidden">
        <div class="flex min-w-0 flex-col gap-2">
            <h1 class="min-w-0 truncate text-[24px]! leading-7! font-semibold! tracking-tight! text-black dark:text-fg">{layout.name}</h1>
            {#if layout.network.showsBadge}
                <StatusBadge class="self-start" status={layout.network.label} type={layout.network.type} />
            {/if}
        </div>
    </div>

    <div class="node-cluster-settings-workspace application-settings-workspace mt-4 grid w-full max-w-none min-w-0 gap-8 lg:mt-0 xl:grid-cols-[210px_minmax(0,1fr)] xl:gap-8">
        <PageMenu {layout} {activeMenu} label="Cluster configuration sections" />
        <div class="application-settings-form flex w-full min-w-0 flex-col gap-6">
            {@render children()}
        </div>
    </div>
</div>
