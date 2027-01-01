<script lang="ts">
    // livewire/project/cluster-{application,stack}/partials/logs.blade.php (Sections\ClusterLogsSection): one log viewer
    // for each replica, open when there is only one.
    import LogViewer from '@/components/server-proxy/LogViewer.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import type { SectionResource } from '../section';

    type LogBlock = {
        workload: string;
        node: string;
        instance: number;
        /** The server of the replica, with `#n` when the server runs more than one. */
        label: string;
        title: string;
        container: string;
        timezone: string | null;
        canRead: boolean;
        canExportRaw: boolean;
    };

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: { isStack: boolean; blocks: LogBlock[]; maxLines: number; urls: Record<'logs' | 'copy' | 'download', string> };
    } = $props();

    const blocks = $derived(sectionProps.blocks);
</script>

<div class="flex w-full flex-col gap-4">
    {#each blocks as block (`${block.workload}-${block.node}-${block.instance}`)}
        {#if !sectionProps.isStack && blocks.length > 1}
            <div class="flex items-center gap-2 px-1">
                <Reicon name="servers" class="size-3.5 text-neutral-400 dark:text-fg-faint" />
                <p class="text-xs font-medium text-neutral-500 dark:text-fg-dim">{block.label}</p>
            </div>
        {/if}
        <div>
            {#if block.canRead}
                <LogViewer collapsible={{ title: block.title, open: blocks.length === 1 }} container={block.container} timezone={block.timezone}
                    maxLines={sectionProps.maxLines} urls={sectionProps.urls} canExportRawLogs={block.canExportRaw}
                    params={{ workload: block.workload, node: block.node, instance: block.instance }} />
            {:else}
                <Callout type="info" title="Hidden (only admins can view)">Container logs can contain secrets.</Callout>
            {/if}
        </div>
    {:else}
        <Empty size="lg" title="Runtime logs unavailable" iconName="file-content"
            description={sectionProps.isStack
                ? 'No service of this stack is placed on a server, so there are no runtime logs to show.'
                : 'This application is not placed on a server, so there are no runtime logs to show.'} />
    {/each}
</div>
